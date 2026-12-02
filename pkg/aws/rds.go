package aws

// RDS emulation: AWS query protocol per SPEC §5. CreateDBInstance starts a
// real postgres:16-alpine / mysql:8 container when Docker is available,
// otherwise returns a simulated (available) instance with an allocated port.

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/dockerx"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

// dockerPullTimeout bounds image pulls when starting DB containers.
const dockerPullTimeout = 3 * time.Minute

const rdsXMLNS = "http://rds.amazonaws.com/doc/2014-10-31/"

type rdsService struct{ svc }

func newRDS(d gateway.Deps) gateway.Service { return &rdsService{svc{deps: d}} }

func (s *rdsService) Provider() string { return "aws" }
func (s *rdsService) Name() string     { return "rds" }

func (s *rdsService) Migrations() []db.Migration {
	return []db.Migration{{
		Name: "aws/rds/001_init",
		SQL: `
CREATE TABLE IF NOT EXISTS aws_rds_instances (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, name)
);`}}
}

func (s *rdsService) RegisterHTTP(mux *http.ServeMux) {
	mux.HandleFunc("/", s.serve)
}

func (s *rdsService) serve(w http.ResponseWriter, r *http.Request) {
	form, err := parseForm(r)
	if err != nil {
		queryError(w, http.StatusBadRequest, "InvalidRequest", err.Error())
		return
	}
	switch form.Get("Action") {
	case "CreateDBInstance":
		s.createDBInstance(w, form)
	case "DescribeDBInstances":
		s.describeDBInstances(w, form)
	case "DeleteDBInstance":
		s.deleteDBInstance(w, form)
	default:
		queryError(w, http.StatusBadRequest, "InvalidAction", "unknown or unsupported action: "+form.Get("Action"))
	}
}

func (s *rdsService) createDBInstance(w http.ResponseWriter, form url.Values) {
	id := form.Get("DBInstanceIdentifier")
	if id == "" {
		queryError(w, http.StatusBadRequest, "MissingParameter", "DBInstanceIdentifier is required")
		return
	}
	if row, _ := s.getPrimary(formContext(form), "aws_rds_instances", id); row != nil {
		queryError(w, http.StatusBadRequest, "DBInstanceAlreadyExists", "DB instance already exists: "+id)
		return
	}
	engine := form.Get("Engine")
	if engine == "" {
		engine = "postgres"
	}
	class := form.Get("DBInstanceClass")
	if class == "" {
		class = "db.t3.micro"
	}
	user := form.Get("MasterUsername")
	if user == "" {
		user = "postgres"
		if strings.HasPrefix(engine, "mysql") {
			user = "root"
		}
	}
	dbName := form.Get("DBName")
	if dbName == "" {
		dbName = "nimbus"
	}

	attrs := map[string]any{
		"DBInstanceIdentifier": id,
		"DBInstanceArn":        arn("rds", s.region(), "db:"+id),
		"Engine":               engine,
		"DBInstanceClass":      class,
		"DBInstanceStatus":     "available",
		"MasterUsername":       user,
		"DBName":               dbName,
		"AllocatedStorage":     20,
		"InstanceCreateTime":   s.nowTS(formContext(form)),
	}

	simulated := true
	port := 0
	containerID := ""
	if d := s.deps.Docker; d != nil && d.Available() {
		image, containerPort, env := rdsContainerSpec(engine, user, form.Get("MasterUserPassword"), dbName)
		port, _ = d.AllocPort()
		ctx, cancel := context.WithTimeout(context.Background(), dockerPullTimeout)
		cid, err := d.RunContainer(ctx, dockerx.ContainerSpec{
			Image: image, Name: "nimbus-rds-" + id, Env: env,
			ExposedPort: containerPort, HostPort: port,
		})
		cancel()
		if err == nil {
			simulated = false
			containerID = cid
		} else {
			s.deps.LoggerOrDefault().Warn("rds: container start failed, simulating", "err", err)
		}
	}
	if port == 0 {
		if d := s.deps.Docker; d != nil {
			port, _ = d.AllocPort()
		}
		if port == 0 {
			port = 15432
		}
	}
	attrs["simulated"] = simulated
	attrs["Endpoint"] = map[string]any{
		"Address": fmt.Sprintf("localhost"),
		"Port":    port,
	}
	if containerID != "" {
		attrs["containerId"] = containerID
	}
	aj, _ := marshalJSON(attrs)
	if err := s.putPrimary(formContext(form), "aws_rds_instances", id, s.region(), aj, nil, nil); err != nil {
		queryError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	s.register(formContext(form), "rds", "db_instance", id, s.region(), attrs)
	queryResponse(w, "CreateDBInstance", rdsXMLNS,
		"<CreateDBInstanceResult>"+dbInstanceXML(attrs)+"</CreateDBInstanceResult>")
}

// rdsContainerSpec maps an engine to its Docker image/env.
func rdsContainerSpec(engine, user, password, dbName string) (image, containerPort string, env []string) {
	if password == "" {
		password = "nimbus"
	}
	if strings.HasPrefix(engine, "mysql") || strings.HasPrefix(engine, "mariadb") {
		return "mysql:8", "3306/tcp", []string{
			"MYSQL_ROOT_PASSWORD=" + password,
			"MYSQL_DATABASE=" + dbName,
		}
	}
	return "postgres:16-alpine", "5432/tcp", []string{
		"POSTGRES_USER=" + user,
		"POSTGRES_PASSWORD=" + password,
		"POSTGRES_DB=" + dbName,
	}
}

func dbInstanceXML(a map[string]any) string {
	ep, _ := a["Endpoint"].(map[string]any)
	return fmt.Sprintf(`<DBInstance><DBInstanceIdentifier>%s</DBInstanceIdentifier><DBInstanceArn>%s</DBInstanceArn>`+
		`<Engine>%s</Engine><DBInstanceClass>%s</DBInstanceClass><DBInstanceStatus>%s</DBInstanceStatus>`+
		`<MasterUsername>%s</MasterUsername><DBName>%s</DBName>`+
		`<Endpoint><Address>%s</Address><Port>%v</Port></Endpoint>`+
		`<AllocatedStorage>%v</AllocatedStorage><InstanceCreateTime>%s</InstanceCreateTime></DBInstance>`,
		xmlEsc(fmt.Sprint(a["DBInstanceIdentifier"])), xmlEsc(fmt.Sprint(a["DBInstanceArn"])),
		xmlEsc(fmt.Sprint(a["Engine"])), xmlEsc(fmt.Sprint(a["DBInstanceClass"])),
		xmlEsc(fmt.Sprint(a["DBInstanceStatus"])), xmlEsc(fmt.Sprint(a["MasterUsername"])),
		xmlEsc(fmt.Sprint(a["DBName"])), xmlEsc(fmt.Sprint(ep["Address"])), ep["Port"],
		a["AllocatedStorage"], xmlEsc(fmt.Sprint(a["InstanceCreateTime"])))
}

func (s *rdsService) describeDBInstances(w http.ResponseWriter, form url.Values) {
	rows, err := s.listPrimary(formContext(form), "aws_rds_instances")
	if err != nil {
		queryError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	filter := form.Get("DBInstanceIdentifier")
	var b strings.Builder
	b.WriteString(`<DescribeDBInstancesResult><DBInstances>`)
	found := false
	for _, row := range rows {
		if filter != "" && row.Name != filter {
			continue
		}
		found = true
		rowCopy := row
		a := ec2Attrs(&rowCopy)
		if _, ok := a["DBInstanceIdentifier"]; !ok {
			a["DBInstanceIdentifier"] = row.Name
			a["DBInstanceArn"] = arn("rds", s.region(), "db:"+row.Name)
			a["DBInstanceStatus"] = "available"
		}
		b.WriteString(dbInstanceXML(a))
	}
	b.WriteString(`</DBInstances></DescribeDBInstancesResult>`)
	if filter != "" && !found {
		queryError(w, http.StatusNotFound, "DBInstanceNotFound", "DB instance "+filter+" not found")
		return
	}
	queryResponse(w, "DescribeDBInstances", rdsXMLNS, b.String())
}

func (s *rdsService) deleteDBInstance(w http.ResponseWriter, form url.Values) {
	id := form.Get("DBInstanceIdentifier")
	row, attrs, err := s.deleteDBInstanceResource(formContext(form), id)
	if err != nil {
		queryError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	if row == nil {
		queryError(w, http.StatusNotFound, "DBInstanceNotFound", "DB instance "+id+" not found")
		return
	}
	attrs["DBInstanceStatus"] = "deleting"
	s.deregister(formContext(form), "rds", "db_instance", id)
	queryResponse(w, "DeleteDBInstance", rdsXMLNS,
		"<DeleteDBInstanceResult>"+dbInstanceXML(attrs)+"</DeleteDBInstanceResult>")
}

// DeleteResource removes a persistent RDS child and primary row before
// adminapi removes the canonical registry entry.
func (s *rdsService) DeleteResource(ctx context.Context, typ, name string) error {
	if typ != "db_instance" {
		return nil
	}
	_, _, err := s.deleteDBInstanceResource(ctx, name)
	return err
}

func (s *rdsService) deleteDBInstanceResource(ctx context.Context, name string) (*primaryRow, map[string]any, error) {
	row, err := s.getPrimary(ctx, "aws_rds_instances", name)
	if err != nil || row == nil {
		return row, nil, err
	}
	attrs := ec2Attrs(row)
	if cid, _ := attrs["containerId"].(string); cid != "" {
		d := s.deps.Docker
		if d == nil || !d.Available() {
			return row, attrs, fmt.Errorf("Docker unavailable while removing RDS container %s", cid)
		}
		cleanupCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := d.StopRemove(cleanupCtx, cid); err != nil {
			return row, attrs, fmt.Errorf("remove RDS container %s: %w", cid, err)
		}
	}
	if err := s.deletePrimary(ctx, "aws_rds_instances", name); err != nil {
		return row, attrs, err
	}
	return row, attrs, nil
}
