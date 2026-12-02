import assert from 'node:assert/strict'
import test from 'node:test'

import {
  buildQuickCreateRequest,
  QUICK_CREATE_SERVICES,
  SERVICE_CATALOG,
  SERVICE_COUNTS,
} from '../src/serviceCatalog.js'

const EXPECTED_CATALOG = {
  aws: [
    's3',
    'sqs',
    'sns',
    'dynamodb',
    'lambda',
    'iam',
    'sts',
    'ec2',
    'ecs',
    'eks',
    'rds',
    'secretsmanager',
    'logs',
    'wafv2',
    'ecr',
    'kms',
    'ssm',
    'events',
    'kinesis',
    'cloudwatch',
    'stepfunctions',
    'apigateway',
    'apigatewayv2',
    'elbv2',
    'route53',
    'cloudfront',
    'acm',
    'autoscaling',
    'cloudformation',
    'dynamodbstreams',
    'firehose',
    'ses',
    'sesv2',
    'kafka',
    'glue',
    'athena',
    'ebs',
    'efs',
    'emr',
    'elasticache',
    'opensearch',
    'cognito',
    'appsync',
    'cloudmap',
    'appconfig',
    'backup',
    'cloudtrail',
    'config',
    'resourcegroups',
    'cloudcontrol',
    'inspector2',
    'organizations',
    'account',
    'bedrock',
    'iot',
    'scheduler',
    'transfer',
    'batch',
    'dsql',
    'rdsdata',
    's3tables',
    's3files',
    'waf',
  ],
  azure: ['blob', 'resourcegroups', 'keyvault', 'vnet', 'acr', 'functions', 'aks'],
  gcp: ['storage', 'pubsub', 'firestore', 'secretmanager', 'run', 'sql', 'gke'],
}

test('quick create covers the complete 77-service catalog', () => {
  assert.deepEqual(SERVICE_CATALOG, EXPECTED_CATALOG)
  assert.deepEqual(SERVICE_COUNTS, { aws: 63, azure: 7, gcp: 7 })
  assert.equal(QUICK_CREATE_SERVICES.length, 77)
  assert.equal(new Set(QUICK_CREATE_SERVICES.map((service) => service.id)).size, 77)
})

test('expanded AWS quick-create actions use their native protocols', () => {
  const ecs = buildQuickCreateRequest('aws/ecs', 'demo-ecs')
  assert.equal(ecs.options.headers['X-Amz-Target'], 'AmazonEC2ContainerServiceV20141113.CreateCluster')
  assert.equal(ecs.options.body.clusterName, 'demo-ecs')

  const eks = buildQuickCreateRequest('aws/eks', 'demo-eks')
  assert.equal(eks.path, '/aws/clusters')
  assert.equal(eks.options.body.name, 'demo-eks')

  const waf = buildQuickCreateRequest('aws/wafv2', 'demo-acl')
  assert.equal(waf.options.headers['X-Amz-Target'], 'AWSWAF_20190729.CreateWebACL')
  assert.equal(waf.options.body.Name, 'demo-acl')

  const ecr = buildQuickCreateRequest('aws/ecr', 'demo-repository')
  assert.equal(ecr.options.headers['X-Amz-Target'], 'AmazonEC2ContainerRegistry_V20150921.CreateRepository')

  const events = buildQuickCreateRequest('aws/events', 'demo-rule')
  assert.equal(events.options.headers['X-Amz-Target'], 'AWSEvents.PutRule')

  const states = buildQuickCreateRequest('aws/stepfunctions', 'demo-state-machine')
  assert.equal(states.options.headers['X-Amz-Target'], 'AWSStepFunctions.CreateStateMachine')

  const httpApi = buildQuickCreateRequest('aws/apigatewayv2', 'demo-http-api')
  assert.equal(httpApi.path, '/aws/v2/apis')
  assert.equal(httpApi.options.body.ProtocolType, 'HTTP')

  const firehose = buildQuickCreateRequest('aws/firehose', 'demo-delivery-stream')
  assert.equal(firehose.options.headers['X-Amz-Target'], 'Firehose_20150804.CreateDeliveryStream')

  const opensearch = buildQuickCreateRequest('aws/opensearch', 'demo-search')
  assert.equal(opensearch.path, '/aws/2021-01-01/opensearch/domain')
})

test('every quick-create entry builds a usable API request', () => {
  for (const service of QUICK_CREATE_SERVICES) {
    const request = buildQuickCreateRequest(service.id, 'dashboard-test')
    assert.match(request.path, /^\/(aws|azure|gcp)\//, service.id)
    assert.ok(request.options, service.id)
    assert.match(request.options.method, /^(POST|PUT)$/, service.id)
  }
})

test('STS is listed as the catalog stateless action', () => {
  const sts = QUICK_CREATE_SERVICES.find((service) => service.id === 'aws/sts')
  assert.equal(sts.persistent, false)
  assert.equal(sts.actionLabel, 'Request')
  assert.match(buildQuickCreateRequest(sts.id, 'demo').options.body, /Action=AssumeRole/)
})
