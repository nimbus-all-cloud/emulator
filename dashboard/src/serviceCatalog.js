const AZURE_SUBSCRIPTION = '00000000-0000-0000-0000-000000000000'
const AZURE_RESOURCE_GROUP = 'nimbus-dashboard'
const GCP_PROJECT = 'nimbus-project'
const GCP_LOCATION = 'us-central1'

const encode = encodeURIComponent
const xml = (value) =>
  String(value).replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;').replaceAll('"', '&quot;')

// Shared dashboard catalog. Keep this aligned with the backend service
// registry so Resources, Services, and the landing-page counts cannot drift.

function awsForm(params) {
  return {
    path: '/aws/',
    options: {
      method: 'POST',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      body: new URLSearchParams(params).toString(),
    },
  }
}

function awsJSON(target, body) {
  return {
    path: '/aws/',
    options: {
      method: 'POST',
      headers: {
        'Content-Type': 'application/x-amz-json-1.1',
        'X-Amz-Target': target,
      },
      body,
    },
  }
}

function awsREST(path, body, method = 'POST') {
  return { path: `/aws${path}`, options: { method, body } }
}

function awsXML(path, body, method = 'POST') {
  return {
    path: `/aws${path}`,
    options: { method, headers: { 'Content-Type': 'application/xml' }, body },
  }
}

function azureARM(providerPath, name, body) {
  return {
    path:
      `/azure/subscriptions/${AZURE_SUBSCRIPTION}/resourceGroups/${AZURE_RESOURCE_GROUP}` +
      `/providers/${providerPath}/${encode(name)}?api-version=2024-01-01`,
    options: { method: 'PUT', body },
  }
}

const RAW_SERVICE_GROUPS = [
  {
    provider: 'aws',
    label: 'AWS',
    services: [
      {
        service: 's3',
        quickLabel: 'S3 bucket',
        placeholder: 'my-bucket',
        build: (name) => ({ path: `/aws/${encode(name)}`, options: { method: 'PUT' } }),
      },
      {
        service: 'sqs',
        quickLabel: 'SQS queue',
        placeholder: 'my-queue',
        build: (name) => awsForm({ Action: 'CreateQueue', QueueName: name }),
      },
      {
        service: 'sns',
        quickLabel: 'SNS topic',
        placeholder: 'my-topic',
        build: (name) => awsForm({ Action: 'CreateTopic', Name: name }),
      },
      {
        service: 'dynamodb',
        quickLabel: 'DynamoDB table',
        placeholder: 'my-table',
        build: (name) =>
          awsJSON('DynamoDB_20120810.CreateTable', {
            TableName: name,
            KeySchema: [{ AttributeName: 'id', KeyType: 'HASH' }],
            AttributeDefinitions: [{ AttributeName: 'id', AttributeType: 'S' }],
            ProvisionedThroughput: { ReadCapacityUnits: 5, WriteCapacityUnits: 5 },
          }),
      },
      {
        service: 'lambda',
        quickLabel: 'Lambda function',
        placeholder: 'my-function',
        build: (name) => ({
          path: '/aws/2015-03-31/functions',
          options: {
            method: 'POST',
            body: {
              FunctionName: name,
              Runtime: 'python3.12',
              Handler: 'handler.handler',
              Role: 'arn:aws:iam::000000000000:role/nimbus-lambda',
              Code: {},
            },
          },
        }),
      },
      {
        service: 'iam',
        quickLabel: 'IAM user',
        placeholder: 'my-user',
        build: (name) => awsForm({ Action: 'CreateUser', UserName: name }),
      },
      {
        service: 'sts',
        quickLabel: 'STS session',
        placeholder: 'my-session',
        fieldLabel: 'Session name',
        actionLabel: 'Request',
        persistent: false,
        build: (name) =>
          awsForm({
            Action: 'AssumeRole',
            RoleArn: `arn:aws:iam::000000000000:role/${name}`,
            RoleSessionName: name,
          }),
      },
      {
        service: 'ec2',
        quickLabel: 'EC2 security group',
        placeholder: 'my-security-group',
        build: (name) =>
          awsForm({
            Action: 'CreateSecurityGroup',
            GroupName: name,
            GroupDescription: 'Created from the Nimbus dashboard',
          }),
      },
      {
        service: 'ecs',
        quickLabel: 'ECS cluster',
        placeholder: 'my-ecs-cluster',
        build: (name) =>
          awsJSON('AmazonEC2ContainerServiceV20141113.CreateCluster', {
            clusterName: name,
          }),
      },
      {
        service: 'eks',
        quickLabel: 'EKS cluster',
        placeholder: 'my-eks-cluster',
        build: (name) => ({
          path: '/aws/clusters',
          options: {
            method: 'POST',
            body: {
              name,
              roleArn: 'arn:aws:iam::000000000000:role/nimbus-eks',
              resourcesVpcConfig: {
                subnetIds: ['subnet-nimbus-a', 'subnet-nimbus-b'],
                endpointPublicAccess: true,
              },
            },
          },
        }),
      },
      {
        service: 'rds',
        quickLabel: 'RDS database',
        placeholder: 'my-database',
        build: (name) =>
          awsForm({
            Action: 'CreateDBInstance',
            DBInstanceIdentifier: name,
            DBInstanceClass: 'db.t3.micro',
            Engine: 'postgres',
            MasterUsername: 'nimbus',
            MasterUserPassword: 'nimbus',
            DBName: 'nimbus',
          }),
      },
      {
        service: 'secretsmanager',
        quickLabel: 'Secrets Manager secret',
        placeholder: 'my-secret',
        build: (name) =>
          awsJSON('secretsmanager.CreateSecret', {
            Name: name,
            Description: 'Created from the Nimbus dashboard',
            SecretString: 'change-me',
          }),
      },
      {
        service: 'logs',
        quickLabel: 'CloudWatch log group',
        placeholder: '/nimbus/my-log-group',
        build: (name) => awsJSON('logs_20140328.CreateLogGroup', { logGroupName: name }),
      },
      {
        service: 'wafv2',
        quickLabel: 'WAFv2 Web ACL',
        placeholder: 'my-web-acl',
        build: (name) =>
          awsJSON('AWSWAF_20190729.CreateWebACL', {
            Name: name,
            Scope: 'REGIONAL',
            DefaultAction: { Allow: {} },
            Rules: [],
            VisibilityConfig: {
              CloudWatchMetricsEnabled: false,
              MetricName: `nimbus-${name}`,
              SampledRequestsEnabled: false,
            },
          }),
      },
      {
        service: 'ecr',
        quickLabel: 'ECR repository',
        placeholder: 'my-repository',
        build: (name) =>
          awsJSON('AmazonEC2ContainerRegistry_V20150921.CreateRepository', {
            repositoryName: name,
          }),
      },
      {
        service: 'kms',
        quickLabel: 'KMS key',
        placeholder: 'key description',
        fieldLabel: 'Description',
        build: (name) => awsJSON('TrentService.CreateKey', { Description: name }),
      },
      {
        service: 'ssm',
        quickLabel: 'SSM parameter',
        placeholder: '/nimbus/my-parameter',
        build: (name) =>
          awsJSON('AmazonSSM.PutParameter', {
            Name: name,
            Type: 'String',
            Value: 'change-me',
            Overwrite: true,
          }),
      },
      {
        service: 'events',
        quickLabel: 'EventBridge rule',
        placeholder: 'my-rule',
        build: (name) =>
          awsJSON('AWSEvents.PutRule', {
            Name: name,
            EventPattern: JSON.stringify({ source: ['nimbus.dashboard'] }),
            State: 'ENABLED',
          }),
      },
      {
        service: 'kinesis',
        quickLabel: 'Kinesis stream',
        placeholder: 'my-stream',
        build: (name) =>
          awsJSON('Kinesis_20131202.CreateStream', { StreamName: name, ShardCount: 1 }),
      },
      {
        service: 'cloudwatch',
        quickLabel: 'CloudWatch metric',
        placeholder: 'RequestCount',
        fieldLabel: 'Metric name',
        actionLabel: 'Publish',
        build: (name) =>
          awsForm({
            Action: 'PutMetricData',
            Namespace: 'Nimbus/Dashboard',
            'MetricData.member.1.MetricName': name,
            'MetricData.member.1.Value': '1',
            'MetricData.member.1.Unit': 'Count',
          }),
      },
      {
        service: 'stepfunctions',
        quickLabel: 'Step Functions machine',
        placeholder: 'my-state-machine',
        build: (name) =>
          awsJSON('AWSStepFunctions.CreateStateMachine', {
            name,
            roleArn: 'arn:aws:iam::000000000000:role/nimbus-step-functions',
            definition: JSON.stringify({
              StartAt: 'Done',
              States: { Done: { Type: 'Succeed' } },
            }),
          }),
      },
      {
        service: 'apigateway',
        quickLabel: 'API Gateway REST API',
        placeholder: 'my-rest-api',
        build: (name) => awsREST('/restapis', { name, description: 'Created from the Nimbus dashboard' }),
      },
      {
        service: 'apigatewayv2',
        quickLabel: 'API Gateway HTTP API',
        placeholder: 'my-http-api',
        build: (name) => awsREST('/v2/apis', { Name: name, ProtocolType: 'HTTP' }),
      },
      {
        service: 'elbv2',
        quickLabel: 'Application Load Balancer',
        placeholder: 'my-load-balancer',
        build: (name) => awsForm({ Action: 'CreateLoadBalancer', Name: name, Type: 'application' }),
      },
      {
        service: 'route53',
        quickLabel: 'Route 53 hosted zone',
        placeholder: 'example.test.',
        build: (name) =>
          awsXML(
            '/2013-04-01/hostedzone',
            `<CreateHostedZoneRequest><Name>${xml(name)}</Name><CallerReference>dashboard-${Date.now()}</CallerReference></CreateHostedZoneRequest>`,
          ),
      },
      {
        service: 'cloudfront',
        quickLabel: 'CloudFront distribution',
        placeholder: 'distribution description',
        fieldLabel: 'Description',
        build: (name) =>
          awsXML(
            '/2020-05-31/distribution',
            `<DistributionConfig><CallerReference>dashboard-${Date.now()}</CallerReference><Comment>${xml(name)}</Comment><Enabled>true</Enabled></DistributionConfig>`,
          ),
      },
      {
        service: 'acm',
        quickLabel: 'ACM certificate',
        placeholder: 'api.example.test',
        fieldLabel: 'Domain name',
        build: (name) => awsJSON('CertificateManager.RequestCertificate', { DomainName: name }),
      },
      {
        service: 'autoscaling',
        quickLabel: 'Auto Scaling group',
        placeholder: 'my-auto-scaling-group',
        build: (name) =>
          awsForm({
            Action: 'CreateAutoScalingGroup',
            AutoScalingGroupName: name,
            MinSize: '0',
            MaxSize: '2',
            DesiredCapacity: '0',
          }),
      },
      {
        service: 'cloudformation',
        quickLabel: 'CloudFormation stack',
        placeholder: 'my-stack',
        build: (name) =>
          awsForm({ Action: 'CreateStack', StackName: name, TemplateBody: JSON.stringify({ Resources: {} }) }),
      },
      {
        service: 'dynamodbstreams',
        quickLabel: 'DynamoDB streamed table',
        placeholder: 'my-streamed-table',
        build: (name) =>
          awsJSON('DynamoDB_20120810.CreateTable', {
            TableName: name,
            KeySchema: [{ AttributeName: 'id', KeyType: 'HASH' }],
            AttributeDefinitions: [{ AttributeName: 'id', AttributeType: 'S' }],
            BillingMode: 'PAY_PER_REQUEST',
            StreamSpecification: { StreamEnabled: true, StreamViewType: 'NEW_AND_OLD_IMAGES' },
          }),
      },
      {
        service: 'firehose',
        quickLabel: 'Firehose delivery stream',
        placeholder: 'my-delivery-stream',
        build: (name) =>
          awsJSON('Firehose_20150804.CreateDeliveryStream', {
            DeliveryStreamName: name,
            DeliveryStreamType: 'DirectPut',
          }),
      },
      {
        service: 'ses',
        quickLabel: 'SES email identity',
        placeholder: 'developer@example.test',
        fieldLabel: 'Email address',
        build: (name) => awsForm({ Action: 'VerifyEmailIdentity', EmailAddress: name }),
      },
      {
        service: 'sesv2',
        quickLabel: 'SESv2 email identity',
        placeholder: 'mail.example.test',
        fieldLabel: 'Email or domain',
        build: (name) => awsREST('/v2/email/identities', { EmailIdentity: name }),
      },
      {
        service: 'kafka',
        quickLabel: 'MSK cluster',
        placeholder: 'my-kafka-cluster',
        build: (name) =>
          awsREST('/v1/clusters', {
            ClusterName: name,
            KafkaVersion: '3.7.x',
            NumberOfBrokerNodes: 3,
            BrokerNodeGroupInfo: { InstanceType: 'kafka.t3.small', ClientSubnets: ['subnet-nimbus-a'] },
          }),
      },
      {
        service: 'glue',
        quickLabel: 'Glue database',
        placeholder: 'my-data-catalog',
        build: (name) => awsJSON('AWSGlue.CreateDatabase', { DatabaseInput: { Name: name } }),
      },
      {
        service: 'athena',
        quickLabel: 'Athena workgroup',
        placeholder: 'my-workgroup',
        build: (name) => awsJSON('AmazonAthena.CreateWorkGroup', { Name: name }),
      },
      {
        service: 'ebs',
        quickLabel: 'EBS direct snapshot',
        placeholder: 'snapshot description',
        fieldLabel: 'Description',
        build: (name) => awsJSON('Ebs.StartSnapshot', { VolumeSize: 1, Description: name }),
      },
      {
        service: 'efs',
        quickLabel: 'EFS file system',
        placeholder: 'my-file-system',
        build: (name) => awsREST('/2015-02-01/file-systems', { CreationToken: name, Encrypted: true }),
      },
      {
        service: 'emr',
        quickLabel: 'EMR cluster',
        placeholder: 'my-emr-cluster',
        build: (name) => awsForm({ Action: 'RunJobFlow', Name: name, ReleaseLabel: 'emr-7.0.0' }),
      },
      {
        service: 'elasticache',
        quickLabel: 'ElastiCache cluster',
        placeholder: 'my-cache',
        build: (name) =>
          awsForm({
            Action: 'CreateCacheCluster',
            CacheClusterId: name,
            Engine: 'redis',
            CacheNodeType: 'cache.t3.micro',
            NumCacheNodes: '1',
          }),
      },
      {
        service: 'opensearch',
        quickLabel: 'OpenSearch domain',
        placeholder: 'my-search-domain',
        build: (name) => awsREST('/2021-01-01/opensearch/domain', { DomainName: name }),
      },
      {
        service: 'cognito', quickLabel: 'Cognito user pool', placeholder: 'my-user-pool',
        build: (name) => awsJSON('AWSCognitoIdentityProviderService.CreateUserPool', { Name: name }),
      },
      {
        service: 'appsync', quickLabel: 'AppSync GraphQL API', placeholder: 'my-graphql-api',
        build: (name) => awsJSON('AppSync.CreateGraphqlApi', { name, authenticationType: 'API_KEY' }),
      },
      {
        service: 'cloudmap', quickLabel: 'Cloud Map service', placeholder: 'my-discovery-service',
        build: (name) => awsJSON('Route53AutoNaming.CreateService', { Name: name }),
      },
      {
        service: 'appconfig', quickLabel: 'AppConfig application', placeholder: 'my-application',
        build: (name) => awsJSON('AppConfig.CreateApplication', { Name: name }),
      },
      {
        service: 'backup', quickLabel: 'Backup vault', placeholder: 'my-backup-vault',
        build: (name) => awsJSON('Backup.CreateBackupVault', { BackupVaultName: name }),
      },
      {
        service: 'cloudtrail', quickLabel: 'CloudTrail trail', placeholder: 'my-trail',
        build: (name) => awsJSON('CloudTrail.CreateTrail', { Name: name, S3BucketName: `${name}-logs` }),
      },
      {
        service: 'config', quickLabel: 'Config recorder', placeholder: 'my-recorder',
        build: (name) => awsJSON('StarlingDoveService.PutConfigurationRecorder', { ConfigurationRecorder: { Name: name } }),
      },
      {
        service: 'resourcegroups', quickLabel: 'AWS resource group', placeholder: 'my-resource-group',
        build: (name) => awsJSON('ResourceGroups.CreateGroup', { Name: name, ResourceQuery: { Type: 'TAG_FILTERS_1_0', Query: '{}' } }),
      },
      {
        service: 'cloudcontrol', quickLabel: 'Cloud Control resource', placeholder: 'AWS::S3::Bucket', fieldLabel: 'Type name',
        build: (name) => awsJSON('CloudControl.CreateResource', { TypeName: name, DesiredState: '{}' }),
      },
      {
        service: 'inspector2', quickLabel: 'Inspector filter', placeholder: 'my-filter',
        build: (name) => awsJSON('Inspector2.CreateFilter', { name, filterAction: 'NONE', filterCriteria: {} }),
      },
      {
        service: 'organizations', quickLabel: 'Organizational unit', placeholder: 'my-organizational-unit',
        build: (name) => awsJSON('AWSOrganizationsV20161128.CreateOrganizationalUnit', { Name: name, ParentId: 'r-nimbus' }),
      },
      {
        service: 'account', quickLabel: 'Account alternate contact', placeholder: 'OPERATIONS', fieldLabel: 'Contact type',
        build: (name) => awsJSON('Account.PutAlternateContact', { AlternateContactType: name, EmailAddress: 'nimbus@example.test', Name: 'Nimbus', PhoneNumber: '+1-555-0100', Title: 'Operator' }),
      },
      {
        service: 'bedrock', quickLabel: 'Bedrock guardrail', placeholder: 'my-guardrail',
        build: (name) => awsJSON('Bedrock.CreateGuardrail', { name, description: 'Created from the Nimbus dashboard' }),
      },
      {
        service: 'iot', quickLabel: 'IoT thing', placeholder: 'my-thing',
        build: (name) => awsJSON('AWSIoTService.CreateThing', { thingName: name }),
      },
      {
        service: 'scheduler', quickLabel: 'EventBridge schedule', placeholder: 'my-schedule',
        build: (name) => awsJSON('Scheduler.CreateSchedule', { Name: name, ScheduleExpression: 'rate(1 hour)', FlexibleTimeWindow: { Mode: 'OFF' } }),
      },
      {
        service: 'transfer', quickLabel: 'Transfer server', placeholder: 'my-transfer-server',
        build: (name) => awsJSON('TransferService.CreateServer', { ServerId: name, Protocols: ['SFTP'] }),
      },
      {
        service: 'batch', quickLabel: 'Batch compute environment', placeholder: 'my-compute-environment',
        build: (name) => awsJSON('Batch.CreateComputeEnvironment', { computeEnvironmentName: name, type: 'MANAGED', state: 'ENABLED' }),
      },
      {
        service: 'dsql', quickLabel: 'Aurora DSQL cluster', placeholder: 'my-dsql-cluster',
        build: (name) => awsJSON('DSQL.CreateCluster', { identifier: name }),
      },
      {
        service: 'rdsdata', quickLabel: 'RDS Data statement', placeholder: 'SELECT 1', fieldLabel: 'SQL statement', actionLabel: 'Execute',
        build: (name) => awsJSON('AWSRDSDataService.ExecuteStatement', { resourceArn: 'arn:aws:rds:us-east-1:000000000000:cluster:nimbus', secretArn: 'arn:aws:secretsmanager:us-east-1:000000000000:secret:nimbus', sql: name }),
      },
      {
        service: 's3tables', quickLabel: 'S3 table bucket', placeholder: 'my-table-bucket',
        build: (name) => awsJSON('S3Tables.CreateTableBucket', { name }),
      },
      {
        service: 's3files', quickLabel: 'S3 file system', placeholder: 'my-file-system',
        build: (name) => awsJSON('S3Files.CreateFileSystem', { name }),
      },
      {
        service: 'waf', quickLabel: 'Classic WAF Web ACL', placeholder: 'my-classic-web-acl',
        build: (name) => awsJSON('AWSWAF_20150824.CreateWebACL', { Name: name, MetricName: `nimbus-${name}` }),
      },
    ],
  },
  {
    provider: 'azure',
    label: 'Azure',
    services: [
      {
        service: 'blob',
        quickLabel: 'Blob container',
        placeholder: 'my-container',
        build: (name) => ({
          path: `/azure/${encode(name)}?restype=container`,
          options: { method: 'PUT' },
        }),
      },
      {
        service: 'resourcegroups',
        quickLabel: 'Resource group',
        placeholder: 'my-resource-group',
        build: (name) => ({
          path: `/azure/subscriptions/${AZURE_SUBSCRIPTION}/resourceGroups/${encode(name)}?api-version=2022-09-01`,
          options: { method: 'PUT', body: { location: 'eastus' } },
        }),
      },
      {
        service: 'keyvault',
        quickLabel: 'Key Vault',
        placeholder: 'my-key-vault',
        build: (name) =>
          azureARM('Microsoft.KeyVault/vaults', name, {
            location: 'eastus',
            properties: {
              tenantId: AZURE_SUBSCRIPTION,
              sku: { family: 'A', name: 'standard' },
              accessPolicies: [],
            },
          }),
      },
      {
        service: 'vnet',
        resourceService: 'network',
        quickLabel: 'Virtual network',
        placeholder: 'my-vnet',
        build: (name) =>
          azureARM('Microsoft.Network/virtualNetworks', name, {
            location: 'eastus',
            properties: { addressSpace: { addressPrefixes: ['10.77.0.0/16'] } },
          }),
      },
      {
        service: 'acr',
        resourceService: 'containerregistry',
        quickLabel: 'Container Registry',
        placeholder: 'myregistry',
        build: (name) =>
          azureARM('Microsoft.ContainerRegistry/registries', name, {
            location: 'eastus',
            sku: { name: 'Standard' },
          }),
      },
      {
        service: 'functions',
        quickLabel: 'Function App',
        placeholder: 'my-function-app',
        build: (name) =>
          azureARM('Microsoft.Web/sites', name, {
            location: 'eastus',
            kind: 'functionapp,linux',
            properties: {},
          }),
      },
      {
        service: 'aks',
        quickLabel: 'AKS cluster',
        placeholder: 'my-aks-cluster',
        build: (name) =>
          azureARM('Microsoft.ContainerService/managedClusters', name, {
            location: 'eastus',
            properties: {
              dnsPrefix: name,
              agentPoolProfiles: [
                { name: 'agentpool', count: 1, vmSize: 'Standard_DS2_v2', mode: 'System' },
              ],
            },
          }),
      },
    ],
  },
  {
    provider: 'gcp',
    label: 'GCP',
    services: [
      {
        service: 'storage',
        quickLabel: 'Cloud Storage bucket',
        placeholder: 'my-gcs-bucket',
        build: (name) => ({
          path: `/gcp/storage/v1/b?project=${GCP_PROJECT}`,
          options: { method: 'POST', body: { name, location: 'us-east1' } },
        }),
      },
      {
        service: 'pubsub',
        quickLabel: 'Pub/Sub topic',
        placeholder: 'my-topic',
        build: (name) => ({
          path: `/gcp/v1/projects/${GCP_PROJECT}/topics/${encode(name)}`,
          options: { method: 'PUT', body: { labels: { source: 'nimbus-dashboard' } } },
        }),
      },
      {
        service: 'firestore',
        quickLabel: 'Firestore document',
        placeholder: 'my-document',
        build: (name) => ({
          path:
            `/gcp/v1/projects/${GCP_PROJECT}/databases/(default)/documents/quick-create` +
            `?documentId=${encode(name)}`,
          options: {
            method: 'POST',
            body: { fields: { name: { stringValue: name }, source: { stringValue: 'nimbus-dashboard' } } },
          },
        }),
      },
      {
        service: 'secretmanager',
        quickLabel: 'Secret Manager secret',
        placeholder: 'my-secret',
        build: (name) => ({
          path: `/gcp/v1/projects/${GCP_PROJECT}/secrets?secretId=${encode(name)}`,
          options: { method: 'POST', body: { replication: { automatic: {} } } },
        }),
      },
      {
        service: 'run',
        quickLabel: 'Cloud Run service',
        placeholder: 'my-service',
        build: (name) => ({
          path:
            `/gcp/v2/projects/${GCP_PROJECT}/locations/${GCP_LOCATION}/services` +
            `?serviceId=${encode(name)}`,
          options: {
            method: 'POST',
            body: { template: { containers: [{ image: 'us-docker.pkg.dev/nimbus/demo/app:latest' }] } },
          },
        }),
      },
      {
        service: 'sql',
        quickLabel: 'Cloud SQL instance',
        placeholder: 'my-sql-instance',
        build: (name) => ({
          path: `/gcp/sql/v1beta4/projects/${GCP_PROJECT}/instances`,
          options: {
            method: 'POST',
            body: {
              name,
              databaseVersion: 'POSTGRES_16',
              region: GCP_LOCATION,
              settings: { tier: 'db-f1-micro' },
            },
          },
        }),
      },
      {
        service: 'gke',
        quickLabel: 'GKE cluster',
        placeholder: 'my-gke-cluster',
        build: (name) => ({
          path: `/gcp/v1/projects/${GCP_PROJECT}/locations/${GCP_LOCATION}/clusters`,
          options: { method: 'POST', body: { cluster: { name, initialNodeCount: 1 } } },
        }),
      },
    ],
  },
]

export const SERVICE_GROUPS = RAW_SERVICE_GROUPS.map((group) => ({
  ...group,
  services: group.services.map((service) => ({
    persistent: true,
    fieldLabel: 'Name',
    actionLabel: 'Create',
    ...service,
    provider: group.provider,
    providerLabel: group.label,
    id: `${group.provider}/${service.service}`,
  })),
}))

export const QUICK_CREATE_SERVICES = SERVICE_GROUPS.flatMap((group) => group.services)

export const SERVICE_CATALOG = Object.fromEntries(
  SERVICE_GROUPS.map((group) => [group.provider, group.services.map((service) => service.service)])
)

export const SERVICE_COUNTS = Object.fromEntries(
  SERVICE_GROUPS.map((group) => [group.provider, group.services.length])
)

export function getServiceDefinition(id) {
  return QUICK_CREATE_SERVICES.find((service) => service.id === id)
}

export function buildQuickCreateRequest(id, rawName) {
  const service = getServiceDefinition(id)
  if (!service) throw new Error(`Unknown quick-create service: ${id}`)
  const name = String(rawName || '').trim()
  if (!name) throw new Error(`${service.fieldLabel} is required`)
  return service.build(name)
}
