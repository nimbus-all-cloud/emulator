package aws

import (
	"encoding/xml"
	"fmt"
	"net/http"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

func (s *extendedAWSService) registerExtendedREST(mux *http.ServeMux) {
	switch s.name {
	case "apigateway":
		mux.HandleFunc("POST /restapis", s.createAPIGatewayV1)
		mux.HandleFunc("GET /restapis", s.listAPIGatewayV1)
		mux.HandleFunc("GET /restapis/{id}", s.getAPIGatewayV1)
		mux.HandleFunc("DELETE /restapis/{id}", s.deleteAPIGatewayV1)
	case "apigatewayv2":
		mux.HandleFunc("POST /v2/apis", s.createAPIGatewayV2)
		mux.HandleFunc("GET /v2/apis", s.listAPIGatewayV2)
		mux.HandleFunc("GET /v2/apis/{id}", s.getAPIGatewayV2)
		mux.HandleFunc("DELETE /v2/apis/{id}", s.deleteAPIGatewayV2)
	case "route53":
		mux.HandleFunc("POST /2013-04-01/hostedzone", s.createHostedZone)
		mux.HandleFunc("GET /2013-04-01/hostedzone", s.listHostedZones)
		mux.HandleFunc("GET /2013-04-01/hostedzone/{id...}", s.getHostedZone)
		mux.HandleFunc("DELETE /2013-04-01/hostedzone/{id...}", s.deleteHostedZone)
		mux.HandleFunc("POST /2013-04-01/hostedzone/{id}/rrset", s.changeResourceRecordSets)
	case "cloudfront":
		mux.HandleFunc("POST /2020-05-31/distribution", s.createDistribution)
		mux.HandleFunc("GET /2020-05-31/distribution", s.listDistributions)
		mux.HandleFunc("GET /2020-05-31/distribution/{id}", s.getDistribution)
		mux.HandleFunc("GET /2020-05-31/distribution/{id}/config", s.getDistributionConfig)
		mux.HandleFunc("PUT /2020-05-31/distribution/{id}/config", s.updateDistribution)
		mux.HandleFunc("DELETE /2020-05-31/distribution/{id}", s.deleteDistribution)
	case "sesv2":
		mux.HandleFunc("POST /v2/email/identities", s.createEmailIdentityV2)
		mux.HandleFunc("GET /v2/email/identities", s.listEmailIdentitiesV2)
		mux.HandleFunc("GET /v2/email/identities/{identity...}", s.getEmailIdentityV2)
		mux.HandleFunc("DELETE /v2/email/identities/{identity...}", s.deleteEmailIdentityV2)
		mux.HandleFunc("POST /v2/email/outbound-emails", s.sendEmailV2)
	case "kafka":
		mux.HandleFunc("POST /v1/clusters", s.createMSKCluster)
		mux.HandleFunc("GET /v1/clusters", s.listMSKClusters)
		mux.HandleFunc("GET /v1/clusters/{cluster...}", s.getMSKCluster)
		mux.HandleFunc("DELETE /v1/clusters/{cluster...}", s.deleteMSKCluster)
	case "efs":
		mux.HandleFunc("POST /2015-02-01/file-systems", s.createEFS)
		mux.HandleFunc("GET /2015-02-01/file-systems", s.listEFS)
		mux.HandleFunc("GET /2015-02-01/file-systems/{id}", s.getEFS)
		mux.HandleFunc("DELETE /2015-02-01/file-systems/{id}", s.deleteEFS)
	case "opensearch":
		mux.HandleFunc("POST /2021-01-01/opensearch/domain", s.createOpenSearchDomain)
		mux.HandleFunc("GET /2021-01-01/opensearch/domain", s.listOpenSearchDomains)
		mux.HandleFunc("GET /2021-01-01/opensearch/domain/{name}", s.getOpenSearchDomain)
		mux.HandleFunc("DELETE /2021-01-01/opensearch/domain/{name}", s.deleteOpenSearchDomain)
	}
}

func (s *extendedAWSService) restBody(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	body := map[string]any{}
	if err := readJSONBody(r, &body); err != nil {
		extendedError(w, http.StatusBadRequest, "BadRequestException", "invalid JSON body")
		return nil, false
	}
	return body, true
}

// API Gateway v1 ------------------------------------------------------------

func (s *extendedAWSService) createAPIGatewayV1(w http.ResponseWriter, r *http.Request) {
	body, ok := s.restBody(w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(str(body["name"]))
	if name == "" {
		extendedError(w, http.StatusBadRequest, "BadRequestException", "name is required")
		return
	}
	id := randHex(5)
	api := map[string]any{"id": id, "name": name, "description": str(body["description"]), "createdDate": s.nowTS(r.Context()), "apiKeySource": stringOr(body["apiKeySource"], "HEADER"), "endpointConfiguration": valueOr(body["endpointConfiguration"], map[string]any{"types": []any{"EDGE"}}), "tags": valueOr(body["tags"], map[string]any{}), "disableExecuteApiEndpoint": false}
	if err := s.putRegionalResource(r.Context(), "", id, api); err != nil {
		extendedError(w, http.StatusInternalServerError, "InternalServerErrorException", err.Error())
		return
	}
	writeExtendedJSON(w, http.StatusCreated, api)
}

func (s *extendedAWSService) listAPIGatewayV1(w http.ResponseWriter, r *http.Request) {
	items := []any{}
	for _, row := range mustRegionalRows(s, r.Context(), "") {
		items = append(items, extendedAttributes(row))
	}
	writeExtendedJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *extendedAWSService) getAPIGatewayV1(w http.ResponseWriter, r *http.Request) {
	_, api, _ := s.regionalResource(r.Context(), "", r.PathValue("id"))
	if api == nil {
		extendedError(w, http.StatusNotFound, "NotFoundException", "REST API not found")
		return
	}
	writeExtendedJSON(w, http.StatusOK, api)
}

func (s *extendedAWSService) deleteAPIGatewayV1(w http.ResponseWriter, r *http.Request) {
	row, _, _ := s.regionalResource(r.Context(), "", r.PathValue("id"))
	if row == nil {
		extendedError(w, http.StatusNotFound, "NotFoundException", "REST API not found")
		return
	}
	_ = s.deleteRegionalResource(r.Context(), row)
	w.WriteHeader(http.StatusAccepted)
}

// API Gateway v2 ------------------------------------------------------------

func (s *extendedAWSService) createAPIGatewayV2(w http.ResponseWriter, r *http.Request) {
	body, ok := s.restBody(w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(str(body["Name"]))
	if name == "" {
		extendedError(w, http.StatusBadRequest, "BadRequestException", "Name is required")
		return
	}
	id := randHex(5)
	protocol := stringOr(body["ProtocolType"], "HTTP")
	api := map[string]any{"ApiId": id, "Name": name, "ProtocolType": protocol, "ApiEndpoint": "https://" + id + ".execute-api." + s.requestRegion(r.Context()) + ".nimbus.local", "CreatedDate": s.nowTS(r.Context()), "RouteSelectionExpression": stringOr(body["RouteSelectionExpression"], "$request.method $request.path"), "Tags": valueOr(body["Tags"], map[string]any{}), "DisableExecuteApiEndpoint": false}
	if err := s.putRegionalResource(r.Context(), "", id, api); err != nil {
		extendedError(w, http.StatusInternalServerError, "InternalServerErrorException", err.Error())
		return
	}
	writeExtendedJSON(w, http.StatusCreated, api)
}

func (s *extendedAWSService) listAPIGatewayV2(w http.ResponseWriter, r *http.Request) {
	items := []any{}
	for _, row := range mustRegionalRows(s, r.Context(), "") {
		items = append(items, extendedAttributes(row))
	}
	writeExtendedJSON(w, http.StatusOK, map[string]any{"Items": items})
}

func (s *extendedAWSService) getAPIGatewayV2(w http.ResponseWriter, r *http.Request) {
	_, api, _ := s.regionalResource(r.Context(), "", r.PathValue("id"))
	if api == nil {
		extendedError(w, http.StatusNotFound, "NotFoundException", "API not found")
		return
	}
	writeExtendedJSON(w, http.StatusOK, api)
}

func (s *extendedAWSService) deleteAPIGatewayV2(w http.ResponseWriter, r *http.Request) {
	row, _, _ := s.regionalResource(r.Context(), "", r.PathValue("id"))
	if row == nil {
		extendedError(w, http.StatusNotFound, "NotFoundException", "API not found")
		return
	}
	_ = s.deleteRegionalResource(r.Context(), row)
	w.WriteHeader(http.StatusNoContent)
}

// Route 53 ------------------------------------------------------------------

const route53XMLNS = "https://route53.amazonaws.com/doc/2013-04-01/"

type createHostedZoneRequest struct {
	Name            string `xml:"Name"`
	CallerReference string `xml:"CallerReference"`
	Config          struct {
		Comment     string `xml:"Comment"`
		PrivateZone bool   `xml:"PrivateZone"`
	} `xml:"HostedZoneConfig"`
}

func (s *extendedAWSService) createHostedZone(w http.ResponseWriter, r *http.Request) {
	var input createHostedZoneRequest
	if err := xml.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil || strings.TrimSpace(input.Name) == "" {
		queryError(w, http.StatusBadRequest, "InvalidInput", "Name is required")
		return
	}
	id := "Z" + strings.ToUpper(randHex(6))
	zone := map[string]any{"Id": "/hostedzone/" + id, "Name": input.Name, "CallerReference": stringOr(input.CallerReference, uuid4()), "Comment": input.Config.Comment, "PrivateZone": input.Config.PrivateZone, "ResourceRecordSetCount": 2}
	if err := s.putRegionalResource(r.Context(), "", id, zone); err != nil {
		queryError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	w.Header().Set("Location", "/2013-04-01/hostedzone/"+id)
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusCreated)
	fmt.Fprintf(w, "%s<CreateHostedZoneResponse xmlns=\"%s\"><HostedZone>%s</HostedZone><ChangeInfo>%s</ChangeInfo><DelegationSet><NameServers><NameServer>ns-1.nimbus.local</NameServer><NameServer>ns-2.nimbus.local</NameServer></NameServers></DelegationSet></CreateHostedZoneResponse>", xmlDecl, route53XMLNS, hostedZoneXML(zone), route53ChangeXML())
}

func hostedZoneXML(zone map[string]any) string {
	return "<Id>" + xmlEsc(str(zone["Id"])) + "</Id><Name>" + xmlEsc(str(zone["Name"])) + "</Name><CallerReference>" + xmlEsc(str(zone["CallerReference"])) + "</CallerReference><Config><Comment>" + xmlEsc(str(zone["Comment"])) + "</Comment><PrivateZone>" + strings.ToLower(fmt.Sprint(zone["PrivateZone"])) + "</PrivateZone></Config><ResourceRecordSetCount>" + fmt.Sprint(zone["ResourceRecordSetCount"]) + "</ResourceRecordSetCount>"
}

func route53ChangeXML() string {
	return "<Id>/change/" + strings.ToUpper(randHex(6)) + "</Id><Status>INSYNC</Status><SubmittedAt>2024-01-01T00:00:00Z</SubmittedAt>"
}

func (s *extendedAWSService) listHostedZones(w http.ResponseWriter, r *http.Request) {
	members := ""
	for _, row := range mustRegionalRows(s, r.Context(), "") {
		members += "<HostedZone>" + hostedZoneXML(extendedAttributes(row)) + "</HostedZone>"
	}
	w.Header().Set("Content-Type", "application/xml")
	fmt.Fprintf(w, "%s<ListHostedZonesResponse xmlns=\"%s\"><HostedZones>%s</HostedZones><IsTruncated>false</IsTruncated><MaxItems>100</MaxItems><Marker></Marker></ListHostedZonesResponse>", xmlDecl, route53XMLNS, members)
}

func route53PathID(r *http.Request) string {
	return strings.TrimPrefix(strings.TrimPrefix(r.PathValue("id"), "/"), "hostedzone/")
}

func (s *extendedAWSService) getHostedZone(w http.ResponseWriter, r *http.Request) {
	_, zone, _ := s.regionalResource(r.Context(), "", route53PathID(r))
	if zone == nil {
		queryError(w, http.StatusNotFound, "NoSuchHostedZone", "hosted zone not found")
		return
	}
	w.Header().Set("Content-Type", "application/xml")
	fmt.Fprintf(w, "%s<GetHostedZoneResponse xmlns=\"%s\"><HostedZone>%s</HostedZone><DelegationSet><NameServers><NameServer>ns-1.nimbus.local</NameServer></NameServers></DelegationSet></GetHostedZoneResponse>", xmlDecl, route53XMLNS, hostedZoneXML(zone))
}

func (s *extendedAWSService) deleteHostedZone(w http.ResponseWriter, r *http.Request) {
	row, _, _ := s.regionalResource(r.Context(), "", route53PathID(r))
	if row == nil {
		queryError(w, http.StatusNotFound, "NoSuchHostedZone", "hosted zone not found")
		return
	}
	_ = s.deleteRegionalResource(r.Context(), row)
	w.Header().Set("Content-Type", "application/xml")
	fmt.Fprintf(w, "%s<DeleteHostedZoneResponse xmlns=\"%s\"><ChangeInfo>%s</ChangeInfo></DeleteHostedZoneResponse>", xmlDecl, route53XMLNS, route53ChangeXML())
}

func (s *extendedAWSService) changeResourceRecordSets(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/xml")
	fmt.Fprintf(w, "%s<ChangeResourceRecordSetsResponse xmlns=\"%s\"><ChangeInfo>%s</ChangeInfo></ChangeResourceRecordSetsResponse>", xmlDecl, route53XMLNS, route53ChangeXML())
}

// CloudFront ----------------------------------------------------------------

const cloudFrontXMLNS = "http://cloudfront.amazonaws.com/doc/2020-05-31/"

type distributionConfigInput struct {
	CallerReference   string `xml:"CallerReference"`
	Comment           string `xml:"Comment"`
	DefaultRootObject string `xml:"DefaultRootObject"`
	Enabled           bool   `xml:"Enabled"`
}

func (s *extendedAWSService) createDistribution(w http.ResponseWriter, r *http.Request) {
	var input distributionConfigInput
	if err := xml.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&input); err != nil {
		queryError(w, http.StatusBadRequest, "InvalidArgument", "invalid DistributionConfig")
		return
	}
	id := strings.ToUpper(randHex(7))
	distribution := map[string]any{"Id": id, "ARN": s.requestARN(r.Context(), "cloudfront", "distribution/"+id), "Status": "Deployed", "DomainName": strings.ToLower(id) + ".cloudfront.nimbus.local", "LastModifiedTime": s.nowTS(r.Context()), "InProgressInvalidationBatches": 0, "ETag": randHex(8), "CallerReference": stringOr(input.CallerReference, uuid4()), "Comment": input.Comment, "DefaultRootObject": input.DefaultRootObject, "Enabled": input.Enabled}
	if err := s.putRegionalResource(r.Context(), "", id, distribution); err != nil {
		queryError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/xml")
	w.Header().Set("Location", "/2020-05-31/distribution/"+id)
	w.Header().Set("ETag", str(distribution["ETag"]))
	w.WriteHeader(http.StatusCreated)
	fmt.Fprintf(w, "%s<Distribution xmlns=\"%s\">%s</Distribution>", xmlDecl, cloudFrontXMLNS, distributionXML(distribution))
}

func distributionXML(distribution map[string]any) string {
	return "<Id>" + xmlEsc(str(distribution["Id"])) + "</Id><ARN>" + xmlEsc(str(distribution["ARN"])) + "</ARN><Status>" + xmlEsc(str(distribution["Status"])) + "</Status><LastModifiedTime>" + xmlEsc(str(distribution["LastModifiedTime"])) + "</LastModifiedTime><InProgressInvalidationBatches>0</InProgressInvalidationBatches><DomainName>" + xmlEsc(str(distribution["DomainName"])) + "</DomainName><ActiveTrustedSigners><Enabled>false</Enabled><Quantity>0</Quantity></ActiveTrustedSigners><ActiveTrustedKeyGroups><Enabled>false</Enabled><Quantity>0</Quantity></ActiveTrustedKeyGroups><DistributionConfig>" + distributionConfigXML(distribution) + "</DistributionConfig><AliasICPRecordals/>"
}

func distributionConfigXML(distribution map[string]any) string {
	return "<CallerReference>" + xmlEsc(str(distribution["CallerReference"])) + "</CallerReference><Aliases><Quantity>0</Quantity></Aliases><DefaultRootObject>" + xmlEsc(str(distribution["DefaultRootObject"])) + "</DefaultRootObject><Origins><Quantity>0</Quantity></Origins><OriginGroups><Quantity>0</Quantity></OriginGroups><DefaultCacheBehavior><TargetOriginId>nimbus</TargetOriginId><ViewerProtocolPolicy>allow-all</ViewerProtocolPolicy><AllowedMethods><Quantity>2</Quantity><Items><Method>GET</Method><Method>HEAD</Method></Items><CachedMethods><Quantity>2</Quantity><Items><Method>GET</Method><Method>HEAD</Method></Items></CachedMethods></AllowedMethods><Compress>false</Compress></DefaultCacheBehavior><CacheBehaviors><Quantity>0</Quantity></CacheBehaviors><CustomErrorResponses><Quantity>0</Quantity></CustomErrorResponses><Comment>" + xmlEsc(str(distribution["Comment"])) + "</Comment><Logging><Enabled>false</Enabled><IncludeCookies>false</IncludeCookies><Bucket></Bucket><Prefix></Prefix></Logging><PriceClass>PriceClass_All</PriceClass><Enabled>" + strings.ToLower(fmt.Sprint(distribution["Enabled"])) + "</Enabled><ViewerCertificate><CloudFrontDefaultCertificate>true</CloudFrontDefaultCertificate><MinimumProtocolVersion>TLSv1</MinimumProtocolVersion><CertificateSource>cloudfront</CertificateSource></ViewerCertificate><Restrictions><GeoRestriction><RestrictionType>none</RestrictionType><Quantity>0</Quantity></GeoRestriction></Restrictions><HttpVersion>http2</HttpVersion><IsIPV6Enabled>true</IsIPV6Enabled>"
}

func (s *extendedAWSService) listDistributions(w http.ResponseWriter, r *http.Request) {
	items := ""
	rows := mustRegionalRows(s, r.Context(), "")
	for _, row := range rows {
		items += "<DistributionSummary>" + distributionXML(extendedAttributes(row)) + "</DistributionSummary>"
	}
	w.Header().Set("Content-Type", "application/xml")
	fmt.Fprintf(w, "%s<DistributionList xmlns=\"%s\"><Marker></Marker><MaxItems>100</MaxItems><IsTruncated>false</IsTruncated><Quantity>%d</Quantity><Items>%s</Items></DistributionList>", xmlDecl, cloudFrontXMLNS, len(rows), items)
}

func (s *extendedAWSService) getDistribution(w http.ResponseWriter, r *http.Request) {
	_, distribution, _ := s.regionalResource(r.Context(), "", r.PathValue("id"))
	if distribution == nil {
		queryError(w, http.StatusNotFound, "NoSuchDistribution", "distribution not found")
		return
	}
	w.Header().Set("Content-Type", "application/xml")
	w.Header().Set("ETag", str(distribution["ETag"]))
	fmt.Fprintf(w, "%s<Distribution xmlns=\"%s\">%s</Distribution>", xmlDecl, cloudFrontXMLNS, distributionXML(distribution))
}

func (s *extendedAWSService) getDistributionConfig(w http.ResponseWriter, r *http.Request) {
	_, distribution, _ := s.regionalResource(r.Context(), "", r.PathValue("id"))
	if distribution == nil {
		queryError(w, http.StatusNotFound, "NoSuchDistribution", "distribution not found")
		return
	}
	w.Header().Set("Content-Type", "application/xml")
	w.Header().Set("ETag", str(distribution["ETag"]))
	fmt.Fprintf(w, "%s<DistributionConfig xmlns=\"%s\">%s</DistributionConfig>", xmlDecl, cloudFrontXMLNS, distributionConfigXML(distribution))
}

func (s *extendedAWSService) updateDistribution(w http.ResponseWriter, r *http.Request) {
	row, distribution, _ := s.regionalResource(r.Context(), "", r.PathValue("id"))
	if row == nil {
		queryError(w, http.StatusNotFound, "NoSuchDistribution", "distribution not found")
		return
	}
	var input distributionConfigInput
	_ = xml.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&input)
	distribution["Comment"], distribution["DefaultRootObject"], distribution["Enabled"] = input.Comment, input.DefaultRootObject, input.Enabled
	distribution["ETag"], distribution["LastModifiedTime"] = randHex(8), s.nowTS(r.Context())
	_ = s.putRegionalResource(r.Context(), "", row.Name, distribution)
	w.Header().Set("ETag", str(distribution["ETag"]))
	w.Header().Set("Content-Type", "application/xml")
	fmt.Fprintf(w, "%s<Distribution xmlns=\"%s\">%s</Distribution>", xmlDecl, cloudFrontXMLNS, distributionXML(distribution))
}

func (s *extendedAWSService) deleteDistribution(w http.ResponseWriter, r *http.Request) {
	row, _, _ := s.regionalResource(r.Context(), "", r.PathValue("id"))
	if row == nil {
		queryError(w, http.StatusNotFound, "NoSuchDistribution", "distribution not found")
		return
	}
	_ = s.deleteRegionalResource(r.Context(), row)
	w.WriteHeader(http.StatusNoContent)
}

// SES v2 --------------------------------------------------------------------

func (s *extendedAWSService) createEmailIdentityV2(w http.ResponseWriter, r *http.Request) {
	body, ok := s.restBody(w, r)
	if !ok {
		return
	}
	identity := strings.TrimSpace(str(body["EmailIdentity"]))
	if identity == "" {
		extendedError(w, http.StatusBadRequest, "BadRequestException", "EmailIdentity is required")
		return
	}
	attrs := map[string]any{"IdentityName": identity, "IdentityType": ternaryString(strings.Contains(identity, "@"), "EMAIL_ADDRESS", "DOMAIN"), "VerifiedForSendingStatus": true, "VerificationStatus": "SUCCESS", "DkimAttributes": map[string]any{"SigningEnabled": true, "Status": "SUCCESS", "Tokens": []any{}}}
	_ = s.putRegionalResource(r.Context(), "", identity, attrs)
	writeExtendedJSON(w, http.StatusOK, attrs)
}

func (s *extendedAWSService) listEmailIdentitiesV2(w http.ResponseWriter, r *http.Request) {
	identities := []any{}
	for _, row := range mustRegionalRows(s, r.Context(), "") {
		attrs := extendedAttributes(row)
		identities = append(identities, map[string]any{"IdentityName": row.Name, "IdentityType": attrs["IdentityType"], "SendingEnabled": true, "VerificationStatus": "SUCCESS"})
	}
	writeExtendedJSON(w, http.StatusOK, map[string]any{"EmailIdentities": identities})
}

func (s *extendedAWSService) getEmailIdentityV2(w http.ResponseWriter, r *http.Request) {
	_, identity, _ := s.regionalResource(r.Context(), "", r.PathValue("identity"))
	if identity == nil {
		extendedError(w, http.StatusNotFound, "NotFoundException", "identity not found")
		return
	}
	writeExtendedJSON(w, http.StatusOK, identity)
}

func (s *extendedAWSService) deleteEmailIdentityV2(w http.ResponseWriter, r *http.Request) {
	row, _, _ := s.regionalResource(r.Context(), "", r.PathValue("identity"))
	if row == nil {
		extendedError(w, http.StatusNotFound, "NotFoundException", "identity not found")
		return
	}
	_ = s.deleteRegionalResource(r.Context(), row)
	w.WriteHeader(http.StatusNoContent)
}

func (s *extendedAWSService) sendEmailV2(w http.ResponseWriter, r *http.Request) {
	writeExtendedJSON(w, http.StatusOK, map[string]any{"MessageId": uuid4()})
}

// Managed Streaming for Apache Kafka ---------------------------------------

func (s *extendedAWSService) createMSKCluster(w http.ResponseWriter, r *http.Request) {
	body, ok := s.restBody(w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(str(body["ClusterName"]))
	if name == "" {
		extendedError(w, http.StatusBadRequest, "BadRequestException", "ClusterName is required")
		return
	}
	arnValue := s.requestARN(r.Context(), "kafka", "cluster/"+name+"/"+uuid4())
	cluster := map[string]any{"ClusterArn": arnValue, "ClusterName": name, "State": "ACTIVE", "CreationTime": s.nowTS(r.Context()), "CurrentVersion": "K" + strings.ToUpper(randHex(4)), "KafkaVersion": stringOr(body["KafkaVersion"], "3.7.x"), "NumberOfBrokerNodes": intOf(body["NumberOfBrokerNodes"]), "BrokerNodeGroupInfo": valueOr(body["BrokerNodeGroupInfo"], map[string]any{}), "EnhancedMonitoring": stringOr(body["EnhancedMonitoring"], "DEFAULT")}
	_ = s.putRegionalResource(r.Context(), "", name, cluster)
	writeExtendedJSON(w, http.StatusOK, map[string]any{"ClusterArn": arnValue, "ClusterName": name, "State": "CREATING"})
}

func (s *extendedAWSService) listMSKClusters(w http.ResponseWriter, r *http.Request) {
	clusters := []any{}
	for _, row := range mustRegionalRows(s, r.Context(), "") {
		clusters = append(clusters, extendedAttributes(row))
	}
	writeExtendedJSON(w, http.StatusOK, map[string]any{"ClusterInfoList": clusters})
}

func (s *extendedAWSService) mskResource(r *http.Request) (*db.Resource, map[string]any) {
	value := r.PathValue("cluster")
	row, attrs, _ := s.regionalResource(r.Context(), "", value)
	if row == nil {
		row, attrs, _ = s.findRegionalResource(r.Context(), "", func(candidate map[string]any) bool { return str(candidate["ClusterArn"]) == value })
	}
	return row, attrs
}

func (s *extendedAWSService) getMSKCluster(w http.ResponseWriter, r *http.Request) {
	_, cluster := s.mskResource(r)
	if cluster == nil {
		extendedError(w, http.StatusNotFound, "NotFoundException", "cluster not found")
		return
	}
	writeExtendedJSON(w, http.StatusOK, map[string]any{"ClusterInfo": cluster})
}

func (s *extendedAWSService) deleteMSKCluster(w http.ResponseWriter, r *http.Request) {
	row, cluster := s.mskResource(r)
	if row == nil {
		extendedError(w, http.StatusNotFound, "NotFoundException", "cluster not found")
		return
	}
	_ = s.deleteRegionalResource(r.Context(), row)
	writeExtendedJSON(w, http.StatusOK, map[string]any{"ClusterArn": cluster["ClusterArn"], "State": "DELETING"})
}

// Elastic File System -------------------------------------------------------

func (s *extendedAWSService) createEFS(w http.ResponseWriter, r *http.Request) {
	body, ok := s.restBody(w, r)
	if !ok {
		return
	}
	token := strings.TrimSpace(str(body["CreationToken"]))
	if token == "" {
		extendedError(w, http.StatusBadRequest, "BadRequest", "CreationToken is required")
		return
	}
	if _, existing, _ := s.findRegionalResource(r.Context(), "", func(attrs map[string]any) bool { return str(attrs["CreationToken"]) == token }); existing != nil {
		writeExtendedJSON(w, http.StatusCreated, existing)
		return
	}
	id := "fs-" + randHex(4)
	encrypted, _ := body["Encrypted"].(bool)
	filesystem := map[string]any{"OwnerId": accountID, "CreationToken": token, "FileSystemId": id, "FileSystemArn": s.requestARN(r.Context(), "elasticfilesystem", "file-system/"+id), "CreationTime": s.nowTS(r.Context()), "LifeCycleState": "available", "Name": str(body["Name"]), "NumberOfMountTargets": 0, "SizeInBytes": map[string]any{"Value": 0}, "PerformanceMode": stringOr(body["PerformanceMode"], "generalPurpose"), "Encrypted": encrypted, "ThroughputMode": stringOr(body["ThroughputMode"], "bursting"), "Tags": valueOr(body["Tags"], []any{})}
	_ = s.putRegionalResource(r.Context(), "", id, filesystem)
	writeExtendedJSON(w, http.StatusCreated, filesystem)
}

func (s *extendedAWSService) listEFS(w http.ResponseWriter, r *http.Request) {
	filesystems := []any{}
	for _, row := range mustRegionalRows(s, r.Context(), "") {
		filesystems = append(filesystems, extendedAttributes(row))
	}
	writeExtendedJSON(w, http.StatusOK, map[string]any{"FileSystems": filesystems})
}

func (s *extendedAWSService) getEFS(w http.ResponseWriter, r *http.Request) {
	_, filesystem, _ := s.regionalResource(r.Context(), "", r.PathValue("id"))
	if filesystem == nil {
		extendedError(w, http.StatusNotFound, "FileSystemNotFound", "file system not found")
		return
	}
	writeExtendedJSON(w, http.StatusOK, map[string]any{"FileSystems": []any{filesystem}})
}

func (s *extendedAWSService) deleteEFS(w http.ResponseWriter, r *http.Request) {
	row, _, _ := s.regionalResource(r.Context(), "", r.PathValue("id"))
	if row == nil {
		extendedError(w, http.StatusNotFound, "FileSystemNotFound", "file system not found")
		return
	}
	_ = s.deleteRegionalResource(r.Context(), row)
	w.WriteHeader(http.StatusNoContent)
}

// OpenSearch Service --------------------------------------------------------

func (s *extendedAWSService) createOpenSearchDomain(w http.ResponseWriter, r *http.Request) {
	body, ok := s.restBody(w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(str(body["DomainName"]))
	if name == "" {
		extendedError(w, http.StatusBadRequest, "ValidationException", "DomainName is required")
		return
	}
	if row, _, _ := s.regionalResource(r.Context(), "", name); row != nil {
		extendedError(w, http.StatusBadRequest, "ResourceAlreadyExistsException", "domain already exists")
		return
	}
	domain := map[string]any{"DomainId": accountID + "/" + name, "DomainName": name, "ARN": s.requestARN(r.Context(), "es", "domain/"+name), "Created": true, "Deleted": false, "Processing": false, "UpgradeProcessing": false, "Endpoint": name + "." + s.requestRegion(r.Context()) + ".opensearch.nimbus.local", "EngineVersion": stringOr(body["EngineVersion"], "OpenSearch_2.13"), "ClusterConfig": valueOr(body["ClusterConfig"], map[string]any{"InstanceType": "t3.small.search", "InstanceCount": 1}), "EBSOptions": valueOr(body["EBSOptions"], map[string]any{"EBSEnabled": true, "VolumeType": "gp3", "VolumeSize": 10}), "AccessPolicies": stringOr(body["AccessPolicies"], "{}"), "SnapshotOptions": map[string]any{"AutomatedSnapshotStartHour": 0}}
	_ = s.putRegionalResource(r.Context(), "", name, domain)
	writeExtendedJSON(w, http.StatusOK, map[string]any{"DomainStatus": domain})
}

func (s *extendedAWSService) listOpenSearchDomains(w http.ResponseWriter, r *http.Request) {
	names := []any{}
	for _, row := range mustRegionalRows(s, r.Context(), "") {
		names = append(names, map[string]any{"DomainName": row.Name, "EngineType": "OpenSearch"})
	}
	writeExtendedJSON(w, http.StatusOK, map[string]any{"DomainNames": names})
}

func (s *extendedAWSService) getOpenSearchDomain(w http.ResponseWriter, r *http.Request) {
	_, domain, _ := s.regionalResource(r.Context(), "", r.PathValue("name"))
	if domain == nil {
		extendedError(w, http.StatusNotFound, "ResourceNotFoundException", "domain not found")
		return
	}
	writeExtendedJSON(w, http.StatusOK, map[string]any{"DomainStatus": domain})
}

func (s *extendedAWSService) deleteOpenSearchDomain(w http.ResponseWriter, r *http.Request) {
	row, domain, _ := s.regionalResource(r.Context(), "", r.PathValue("name"))
	if row == nil {
		extendedError(w, http.StatusNotFound, "ResourceNotFoundException", "domain not found")
		return
	}
	_ = s.deleteRegionalResource(r.Context(), row)
	domain["Deleted"] = true
	writeExtendedJSON(w, http.StatusOK, map[string]any{"DomainStatus": domain})
}
