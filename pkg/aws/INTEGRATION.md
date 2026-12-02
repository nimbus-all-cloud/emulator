# internal/aws — Integration Notes

## Entry point

```go
import "nimbus/internal/aws"

services := aws.Services(deps) // []gateway.Service — 63 entries (iam + sts split)
```

The `internal/app` composition root registers this slice through its central
service registry:

```go
services = append(services, aws.Services(deps)...)
```

Migrations are collected the usual way (`svc.Migrations()` for each service);
names are prefixed `aws/<service>/NNN_*.sql`-style (`aws/s3/001_init` ...).

## Service names (router-visible)

| Name | Protocol | Notes |
|------|----------|-------|
| `s3` | REST-XML | broad `/` patterns; path + virtual-host style; implicit fallback; AWS-provider refresh defaults/errors for optional bucket subresources |
| `sqs` | query (`Action=`) | XML ns `http://queue.amazonaws.com/doc/2012-11-05/` |
| `sns` | query | fan-out to SQS subscriptions + `resource_links` (`subscribes`) |
| `dynamodb` | JSON (`X-Amz-Target: DynamoDB_20120810.*`) | |
| `lambda` | REST JSON `/2015-03-31/functions...` | Docker → local python3/node → simulated invoke |
| `iam` | query | users + roles |
| `sts` | query | AssumeRole / GetCallerIdentity / GetSessionToken (stateless, no tables) |
| `ec2` | query | instances, security groups, vpcs, subnets |
| `ecs` | JSON (`AmazonEC2ContainerServiceV20141113.*`) | clusters, task definitions, services, simulated tasks |
| `eks` | REST JSON `/clusters...` | clusters, node groups, add-ons; privileged/readiness-gated Docker k3s → simulated fallback |
| `rds` | query | Docker `postgres:16-alpine`/`mysql:8`, simulated fallback (`"simulated":true`) |
| `secretsmanager` | JSON (`secretsmanager.*`) | versioned secret values |
| `logs` | JSON (`logs_20140328.*`) | CloudWatch Logs |
| `wafv2` | JSON (`AWSWAF_20190729.*`) | Web ACLs, IP sets, rule groups, associations, lock tokens |
| `ecr`, `kms`, `ssm`, `events`, `kinesis`, `cloudwatch`, `stepfunctions` | native JSON or Query | durable P1 control/data-plane subsets; KMS also exposes `nimbus.aws.kms.v1.KMS` gRPC over the same state |
| `apigateway`, `apigatewayv2`, `route53`, `cloudfront`, `sesv2`, `kafka`, `efs`, `opensearch` | native REST JSON/XML | registry-backed P2/P3 control-plane subsets |
| `elbv2`, `autoscaling`, `cloudformation`, `ses`, `emr`, `elasticache` | Query | registry-backed P2/P3 control-plane subsets |
| `acm`, `dynamodbstreams`, `firehose`, `glue`, `athena`, `ebs` | native JSON | registry-backed P2/P3 control/data-receipt subsets |
| `cognito`, `appsync`, `cloudmap`, `appconfig`, `backup`, `cloudtrail`, `config`, `resourcegroups`, `cloudcontrol`, `inspector2`, `organizations`, `account` | native target JSON or REST JSON | registry-backed P4 application/governance subsets |
| `bedrock`, `iot`, `scheduler`, `transfer`, `batch`, `dsql`, `rdsdata`, `s3tables`, `s3files`, `waf` | native target JSON or REST JSON | registry-backed P5 specialized subsets; `waf` is classic 2015 WAF, separate from `wafv2` |

Query-protocol services each register only `/`; the gateway router
disambiguates by `Action=` name (exact table already covers every operation
implemented here) or the SigV4 credential-scope service.

## Resource registry types (for dashboard / cost engine)

| Service | `type` | Registry name |
|---------|--------|---------------|
| s3 | `bucket` | bucket name |
| sqs | `queue` | queue name |
| sns | `topic` | topic name |
| dynamodb | `table` | table name |
| lambda | `function` | function name |
| iam | `user`, `role` | user/role name |
| ec2 | `instance`, `security_group`, `vpc`, `subnet` | `i-*` / group name / `vpc-*` / `subnet-*` |
| ecs | `cluster`, `task_definition`, `service`, `task` | name, `family:revision`, or cluster-prefixed key |
| eks | `cluster`, `nodegroup`, `addon` | cluster name or `cluster:name` |
| rds | `db_instance` | DBInstanceIdentifier |
| secretsmanager | `secret` | secret name |
| logs | `log_group` | log group name |
| wafv2 | `web_acl`, `ip_set`, `rule_group`, `association` | scope-prefixed name or generated association id |
| ecr / kms / ssm | `repository` / `key`,`alias` / `parameter` | native name or generated key id |
| events / kinesis / cloudwatch / stepfunctions | `rule`,`event_bus` / `stream` / `metric` / `state_machine`,`execution` | native name or generated execution id |
| apigateway / apigatewayv2 | `rest-api` / `api` | generated API id |
| elbv2 | `load-balancer`, `target-group` | native name |
| route53 / cloudfront / acm | `hosted-zone` / `distribution` / `certificate` | generated id or certificate domain |
| autoscaling / cloudformation | `auto-scaling-group` / `stack` | native name |
| dynamodbstreams / firehose | `stream` / `delivery-stream` | stream ARN/table identity or native name |
| ses / sesv2 | `identity` / `email-identity` | email/domain identity |
| kafka / emr | `cluster` | native name or generated cluster id |
| glue | `database`, `table` | database name or `database/table` |
| athena / ebs / efs | `workgroup` / `snapshot` / `file-system` | native or generated id |
| elasticache / opensearch | `cache-cluster` / `domain` | native name |
| cognito / appsync / cloudmap / appconfig | `user-pool` / `graphql-api` / `service` / `application` | native name or generated id |
| backup / cloudtrail / config / resourcegroups | `backup-vault` / `trail` / `configuration-recorder` / `group` | native name |
| cloudcontrol / inspector2 / organizations / account | `resource` / `filter` / `organizational-unit` / `alternate-contact` | native name or generated id |
| bedrock / iot / scheduler / transfer / batch | `guardrail` / `thing` / `schedule` / `server` / `compute-environment` | native name or generated id |
| dsql / rdsdata / s3tables / s3files / waf | `cluster` / `statement` / `table-bucket` / `file-system` / `web-acl` | native name or generated id |

`RegisterResource` is called on every create (with full canonical attributes
JSON) and `DeregisterResource` on every delete. Terminated EC2 instances are
deregistered but keep a `terminated` row for API fidelity. Force-deleted
secrets are removed immediately; windowed deletes are deregistered
immediately and hidden from List/Get.

## Primary tables (contract addendum A)

Most services' first-listed table follows
`(name PK, region, attributes JSON, created_at, updated_at)`; List/Describe
operations are built from these tables, so terraform-imported minimal rows
are immediately visible (covered by `TestTerraformStyleImportRowVisible`).

ECS, EKS, WAFv2, all 20 P2/P3 services, and all 22 P4/P5 services deliberately use the core
`resources` row as their canonical control-plane record and therefore return
no service-specific migrations. P2–P5 IDs add `@partition:region` while the
display name remains the native logical name. Extra fidelity tables:
`aws_s3_objects`, `aws_s3_uploads`, `aws_s3_parts`,
`aws_sqs_messages`, `aws_sns_subscriptions`, `aws_dynamodb_items`,
`aws_lambda_invocations`, `aws_secret_versions`, `aws_cw_log_streams`,
`aws_cw_log_events`.

## Cross-service behaviour

- **SNS → SQS fan-out**: `Publish` enqueues an SNS `Notification` envelope
  JSON into every subscribed SQS queue (internal call) and records a
  `resource_links` row `aws/sns/topic/<t> -> aws/sqs/queue/<q>` with
  link_type `subscribes` at `Subscribe` time. HTTP(S) subscriptions get a
  best-effort async POST.
- **Lambda code from S3**: `CreateFunction` accepts `Code.S3Bucket`/`S3Key`
  resolved against the local S3 store, or base64 `ZipFile`.
- **Invoke fallback chain**: Docker (`public.ecr.aws/lambda/<runtime>`,
  overridable via `NIMBUS_LAMBDA_IMAGE_PREFIX` env, zip bind-mounted at
  `/var/task`) → local `python3`/`node` subprocess when the interpreter and
  a recognizable handler file exist → simulated 200 with `simulated:true`
  in the invocation log row (`aws_lambda_invocations`).

## Credentials, workspace, and location context

Cloud credentials are not checked against AWS; SigV4 headers are used for
routing, principal extraction, and region inference. With Nimbus auth enabled,
the independent `X-Nimbus-Token`/workspace/service-scope boundary is enforced.
`X-Nimbus-Region` and `X-Nimbus-Partition` override the default/inferred
location and are attached to HTTP and gRPC request context.

EventBridge implements `gateway.LifecycleService`: its scheduler starts only
after all migrations and extensions are ready, evaluates workspace clocks,
and uses a compare-and-swap update so replicas cannot fire one due rule twice.

## Notes for registry wiring

- `sts` returns `nil` migrations — safe to include in the migration loop.
- The embedded provider base implements `gateway.ServiceResourceDeleter` for
  every table-backed AWS registry type. Dashboard single/select-all cleanup
  deletes its workspace-scoped primary row and dependent data: S3
  objects/uploads/parts, SQS messages, SNS subscriptions, DynamoDB items,
  secret versions, log streams/events, Lambda invocations, ECR images,
  EventBridge targets, and Kinesis records. Registry-canonical control-plane
  types require no secondary-table action.
- The admin API discovers `gateway.ResourceDeleter` per app instance. EKS
  implements it so dashboard single/select-all deletion stops and removes its
  K3s child and cascades node groups/add-ons before the canonical cluster row
  is removed. RDS uses the same contract for its database child and primary
  row. Cleanup errors retain the resource for retry.
- EKS uses the shared `dockerx.RunK3s` lifecycle: pinned image (overridable by
  `NIMBUS_K3S_IMAGE`), privilege on the child only, an in-container `/readyz`
  healthcheck, bounded failure logs, cleanup, and simulated fallback.
