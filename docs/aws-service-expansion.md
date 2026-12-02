# AWS Service Expansion

This page is the working tracker for expanding Nimbus's AWS coverage. The
comparison baseline is the
[ministack supported-services matrix](https://github.com/ministackorg/ministack/tree/main#supported-services),
reviewed through **2026-08-30**. That matrix is a planning input, not an automatic
Nimbus support claim: a service moves to **Supported** here only after it has a
registered handler, dashboard/catalog entry, durable resource state, and
automated API coverage.

## Delivered increments

| Service | Status | Nimbus scope delivered | Known reference gap |
|---------|--------|------------------------|---------------------|
| ECS | **Supported subset** | Clusters, task definitions, services, tasks, tags, and account settings through the AWS JSON protocol | `RunTask` is control-plane simulation; container instances, capacity-provider lifecycle, execute-command, task sets, metadata, and container credentials remain backlog |
| EKS | **Supported subset** | Clusters, managed node groups, and add-ons through REST JSON; k3s when Docker is reachable, simulated fallback otherwise | Access entries/policies, encryption config, identity-provider config, and EKS tag endpoints remain backlog |
| WAFv2 | **Supported subset** | Web ACLs, IP sets, rule groups, associations, tags, capacity checks, managed-rule-group description, and lock-token enforcement | Logging configuration and the broader integration surface are not modeled |
| ECR | **Supported subset** | Repository and image metadata lifecycle, policy/config metadata, authorization token, and tags over the native JSON protocol | Layer upload/download and registry Docker Distribution endpoints remain backlog |
| KMS | **Supported subset** | Symmetric key/alias lifecycle, AES-GCM encrypt/decrypt/re-encrypt, data-key generation, tags, and a custom Nimbus gRPC compatibility surface over the same state | Asymmetric/HMAC keys, grants, custom key stores, signing, and imported material remain backlog; AWS itself has no KMS gRPC protocol |
| SSM Parameter Store | **Supported subset** | Parameter put/get/list/path/delete/history and tags; values remain outside registry/evidence metadata | Documents, commands, sessions, associations, maintenance windows, and deeper label/history behavior remain backlog |
| EventBridge | **Supported subset** | Rules, targets, PutEvents receipts, custom event buses, enable/disable, tags, and deterministic `rate`/basic `cron` schedules with cross-replica claims | Pattern-to-target delivery, rich cron/calendar syntax, archives/replays, API destinations, and pipes are not modeled; Scheduler is a separate 1.0 service |
| Kinesis | **Supported subset** | Stream lifecycle, one-shard PutRecord(s), iterators/GetRecords, and tags | Resharding, enhanced fan-out, consumers, encryption, metrics, and multi-shard hash routing remain backlog |
| CloudWatch Metrics | **Supported subset** | PutMetricData, ListMetrics, GetMetricStatistics, and GetMetricData through the Query API | Alarms, dashboards, anomaly detection, metric streams, percentile/statistical aggregation, and retention tiers remain backlog |
| Step Functions | **Supported subset** | State-machine lifecycle, deterministic execution lifecycle/history, sync execution, and tags | ASL interpretation, activities, callbacks, Map/service integrations, versions/aliases, and distributed execution remain backlog |
| API Gateway v1 | **Supported subset** | REST API create/list/get/delete over native REST JSON paths | Resources, methods, stages, deployments, keys, usage plans, and request execution remain backlog |
| API Gateway v2 | **Supported subset** | HTTP/WebSocket API create/list/get/delete over native REST JSON paths | Routes, integrations, authorizers, stages, deployments, mappings, and request execution remain backlog |
| ELBv2 | **Supported subset** | Load-balancer and target-group create/describe/delete through Query | Listeners, rules, target registration/health, attributes, and traffic proxying remain backlog |
| Route 53 | **Supported subset** | Hosted-zone lifecycle plus deterministic record-set change receipts over REST-XML | Record storage/resolution, health checks, traffic policies, domains, and resolver APIs remain backlog |
| CloudFront | **Supported subset** | Distribution create/list/get/config/update/delete over REST-XML | Cache behavior execution, invalidations, functions, key groups, origins, and edge data plane remain backlog |
| ACM | **Supported subset** | Certificate request/list/describe/delete and tags over native JSON | Validation workflow, private CA, import/export, renewal, and real certificate material remain backlog |
| Auto Scaling | **Supported subset** | Auto Scaling group create/update/describe/delete through Query | Launch configuration/templates, policies, lifecycle hooks, instances, metrics, and actual capacity changes remain backlog |
| CloudFormation | **Supported subset** | Stack create/update/describe/list/delete and retained GetTemplate | Templates are not evaluated; resources, events, change sets, drift, StackSets, and transforms remain backlog |
| DynamoDB Streams | **Supported subset** | DynamoDB-controlled stream lifecycle, list/describe, shard iterators, and deterministic reads | Item change records, multiple shards, retention, trim horizon, and realistic sequence progression remain backlog |
| Firehose | **Supported subset** | Delivery-stream lifecycle and PutRecord/PutRecordBatch receipts | Buffering, transformations, destination delivery, backup, encryption, and failure handling remain backlog |
| SES | **Supported subset** | Identity verification lifecycle and deterministic SendEmail/SendRawEmail receipts through Query | SMTP, actual delivery, templates, configuration sets, reputation, suppression, and feedback remain backlog |
| SES v2 | **Supported subset** | Email-identity lifecycle and outbound-email receipts over REST JSON | Account/dedicated-IP/configuration-set/contact-list APIs and actual delivery remain backlog |
| MSK | **Supported subset** | Provisioned cluster create/list/get/delete over native REST JSON | Brokers are not launched; serverless/replicator/configuration/operation/connect APIs remain backlog |
| Glue | **Supported subset** | Data Catalog database and table create/get/list/delete through native JSON | Crawlers, jobs, workflows, schema registry, sessions, partitions, and execution remain backlog |
| Athena | **Supported subset** | Workgroup lifecycle plus deterministic query start/status/results | SQL execution, catalogs/databases, prepared statements, capacity, notebooks, and result storage remain backlog |
| EBS direct APIs | **Supported subset** | Snapshot start/block receipt/complete, list/get block metadata, changed-block list, and cleanup | Block payload persistence, checksums, lineage, encryption, and EC2 snapshot integration remain backlog |
| EFS | **Supported subset** | File-system create/list/get/delete over native REST JSON | Mount targets, access points, policies, replication, lifecycle, backup, and NFS data plane remain backlog |
| EMR | **Supported subset** | Job-flow run/list/describe/terminate through Query | EC2 provisioning, steps, instance groups/fleets, Studio, Serverless, containers, and job execution remain backlog |
| ElastiCache | **Supported subset** | Cache-cluster create/describe/delete through Query | Redis/Memcached processes, replication groups, serverless, subnet/parameter groups, snapshots, and endpoints remain backlog |
| OpenSearch | **Supported subset** | Domain create/list/get/delete over native REST JSON | Search data plane, mappings/indexing, VPC/security policy, packages, upgrades, serverless, and ingestion remain backlog |
| Cognito | **Supported subset** | User-pool create/describe/list/delete | Users, groups, clients, identity pools, hosted UI, and token issuance remain backlog |
| AppSync | **Supported subset** | GraphQL API create/get/list/delete | Schema, resolvers, data sources, API keys, and GraphQL execution remain backlog |
| Cloud Map | **Supported subset** | Service create/get/list/delete | Namespace and instance registration/discovery remain backlog |
| AppConfig | **Supported subset** | Application create/get/list/delete | Environments, profiles, deployments, extensions, and data-plane retrieval remain backlog |
| AWS Backup | **Supported subset** | Backup-vault create/describe/list/delete | Plans, selections, jobs, recovery points, restores, and vault policies remain backlog |
| CloudTrail | **Supported subset** | Trail create/get/list/delete | Event ingestion/query, channels, event data stores, and insight selectors remain backlog |
| AWS Config | **Supported subset** | Configuration-recorder put/describe/delete | Recorder execution, delivery channels, rules, aggregators, evaluations, and conformance packs remain backlog |
| Resource Groups | **Supported subset** | Group create/get/list/delete | Resource-query evaluation, membership, tagging, and group configuration remain backlog |
| Cloud Control API | **Supported subset** | Generic resource create/get/list/delete receipts | Type schema discovery, asynchronous progress polling, and real downstream provisioning remain backlog |
| Inspector2 | **Supported subset** | Filter create/get/list/delete | Scan execution, findings, coverage, account/delegation, and CIS scans remain backlog |
| Organizations | **Supported subset** | Organizational-unit create/describe/list/delete | Organizations, accounts, roots, policies, handshakes, delegation, and full hierarchy remain backlog |
| Account | **Supported subset** | Alternate-contact put/get/list/delete | Primary contact, regions, account closure, and validation flows remain backlog |
| Bedrock | **Supported subset** | Guardrail create/get/list/delete | Model invocation, agents, knowledge bases, model customization, evaluation, and runtime APIs remain backlog |
| IoT Core | **Supported subset** | Thing create/describe/list/delete | Certificates, policies, shadows, jobs, rules, MQTT, and device data plane remain backlog |
| EventBridge Scheduler | **Supported subset** | Schedule create/get/list/delete | Target invocation, groups, flexible windows, retry/dead-letter behavior, and rich cron remain backlog |
| Transfer Family | **Supported subset** | Server create/describe/list/delete | Protocol endpoints, users, workflows, connectors, certificates, and file data plane remain backlog |
| AWS Batch | **Supported subset** | Compute-environment create/describe/list/delete | Queues, job definitions, scheduling policies, jobs, and compute execution remain backlog |
| Aurora DSQL | **Supported subset** | Cluster create/get/list/delete | Database sessions, SQL/data plane, peering, witness regions, and credentials remain backlog |
| RDS Data API | **Supported subset** | Statement execute/get/list/delete receipts | SQL execution, transactions, result metadata, records, and RDS cluster integration remain backlog |
| S3 Tables | **Supported subset** | Table-bucket create/get/list/delete | Namespaces, tables, maintenance, policies, and Iceberg data plane remain backlog |
| S3 Files | **Supported subset** | File-system create/get/list/delete | File operations, access points, shares, permissions, and S3 data integration remain backlog |
| WAF Classic | **Supported subset** | Web ACL create/get/list/delete using the 2015 target | Rules, conditions, updates, associations, logging, and request evaluation remain backlog |

All 52 expanded registrations are present in the user-visible/operational layers:

- the gateway registry and startup service count;
- `GET /api/v1/services` with enable/disable support;
- the dashboard's Resources quick-create selector and service filter;
- unit plus raw-HTTP conformance coverage;
- static cost entries and Terraform mappings where an AWS Terraform resource
  exists (DynamoDB Streams remains table-owned rather than standalone).

## Existing overlap with the reference

Nimbus also has working subsets for S3, SQS, SNS, DynamoDB, Lambda, IAM,
STS, EC2, RDS, Secrets Manager, and CloudWatch Logs. “Overlap” does not imply
operation-for-operation parity; the authoritative Nimbus operation list is
[Supported Services](https://github.com/nimbus-all-cloud/site/blob/main/docs/supported-services.md).

## Remaining AWS work

The approved P1–P5 registration backlog is delivered. Remaining work is
deeper operation and data-plane fidelity inside those registered services,
plus metadata endpoints such as IMDS and ECS task metadata/credentials. These
gaps are documented per service above and do not increase the dashboard
service count until a separately addressable AWS service is implemented.

Metadata endpoints (IMDS and ECS task metadata/credentials) and deeper
operation parity for already registered services are tracked alongside the
owning service rather than counted as separate dashboard services.

## Definition of done for another service

1. Register a real `gateway.Service` and route its native AWS protocol.
2. Persist canonical state in SQLite and PostgreSQL-compatible storage.
3. Register/deregister every created resource for the dashboard, topology,
   cost, and Terraform views.
4. Add the admin catalog and a working dashboard quick-create action.
5. Add lifecycle, routing, error-shape, and conformance tests.
6. Update `supported-services.md`, API/architecture docs, counts, and this
   tracker without claiming unimplemented operations.

## Change log

| Date | Update | Evidence |
|------|--------|----------|
| 2026-08-24 | Added ECS, EKS, and WAFv2 supported subsets; AWS catalog 11 → 14 and total catalog 25 → 28 | Backend unit/routing tests, dashboard catalog tests, 28-service conformance report, and live PostgreSQL Compose verification (including real EKS k3s mode) |
| 2026-08-24 | Captured the remaining ministack-derived families as a prioritized backlog | This tracker and the canonical Supported Services matrix |
| 2026-08-27 | Delivered the AWS P1 supported subsets: ECR, KMS, SSM Parameter Store, EventBridge, Kinesis, CloudWatch Metrics, and Step Functions; AWS catalog 14 → 21 and total catalog 28 → 35 | Native lifecycle/routing tests, dashboard quick-create tests, Terraform mappings where the primary-table contract applies, pricing entries, and a green 35-service conformance report (154 passed, 0 failed, 4 Docker-only skips) |
| 2026-08-27 | Delivered all P2/P3 supported subsets and region/partition-qualified state; AWS catalog 21 → 41 and total catalog 35 → 55 | Native lifecycle/region tests, 55 dashboard quick-create entries, registry-only Terraform mappings, complete pricing coverage, and conformance report with 214 passed operations, 0 failures, and 4 Docker-only skips |
| 2026-08-30 | Delivered all 22 P4/P5 supported subsets; AWS catalog 41 → 63 and total catalog 55 → 77 | Native lifecycle plus region/partition tests, 77 dashboard quick-create entries, pricing coverage, SigV4/target routing aliases, and conformance report with 300 passed operations, 0 failures, and 4 Docker-only skips |
