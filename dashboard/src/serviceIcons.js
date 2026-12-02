// Official cloud-service SVGs sourced from DataDef and bundled under
// dashboard/public/service-icons. Keep their original colors and geometry.
// Canonical entries must remain aligned with SERVICE_CATALOG.
//
// Some provider API variants do not have a distinct mark in DataDef's current
// packs. Those entries intentionally reuse the closest official service or
// product-family icon: for example API Gateway v2 uses API Gateway, and S3
// Tables uses S3.

export const DATADEF_ICON_ROOT = '/service-icons'

export const SERVICE_ICON_FILE = Object.freeze({
  'aws/s3': 'aws/aws-simple-storage-service.svg',
  'aws/sqs': 'aws/aws-simple-queue-service.svg',
  'aws/sns': 'aws/aws-simple-notification-service.svg',
  'aws/dynamodb': 'aws/aws-dynamodb.svg',
  'aws/lambda': 'aws/aws-lambda.svg',
  'aws/iam': 'aws/aws-identity-and-access-management.svg',
  'aws/sts': 'aws/aws-identity-and-access-management.svg',
  'aws/ec2': 'aws/aws-ec2.svg',
  'aws/ecs': 'aws/aws-elastic-container-service.svg',
  'aws/eks': 'aws/aws-elastic-kubernetes-service.svg',
  'aws/rds': 'aws/aws-rds.svg',
  'aws/secretsmanager': 'aws/aws-secrets-manager.svg',
  'aws/logs': 'aws/aws-cloudwatch.svg',
  'aws/wafv2': 'aws/aws-waf.svg',
  'aws/ecr': 'aws/aws-elastic-container-registry.svg',
  'aws/kms': 'aws/aws-key-management-service.svg',
  'aws/ssm': 'aws/aws-systems-manager.svg',
  'aws/events': 'aws/aws-eventbridge.svg',
  'aws/kinesis': 'aws/aws-kinesis-data-streams.svg',
  'aws/cloudwatch': 'aws/aws-cloudwatch.svg',
  'aws/stepfunctions': 'aws/aws-step-functions.svg',
  'aws/apigateway': 'aws/aws-api-gateway.svg',
  'aws/apigatewayv2': 'aws/aws-api-gateway.svg',
  'aws/elbv2': 'aws/aws-elastic-load-balancing.svg',
  'aws/route53': 'aws/aws-route-53.svg',
  'aws/cloudfront': 'aws/aws-cloudfront.svg',
  'aws/acm': 'aws/aws-certificate-manager.svg',
  'aws/autoscaling': 'aws/aws-auto-scaling.svg',
  'aws/cloudformation': 'aws/aws-cloudformation.svg',
  'aws/dynamodbstreams': 'aws/aws-dynamodb.svg',
  'aws/firehose': 'aws/aws-data-firehose.svg',
  'aws/ses': 'aws/aws-simple-email-service.svg',
  'aws/sesv2': 'aws/aws-simple-email-service.svg',
  'aws/kafka': 'aws/aws-managed-streaming-for-apache-kafka.svg',
  'aws/glue': 'aws/aws-glue.svg',
  'aws/athena': 'aws/aws-athena.svg',
  'aws/ebs': 'aws/aws-elastic-block-store.svg',
  'aws/efs': 'aws/aws-efs.svg',
  'aws/emr': 'aws/aws-emr.svg',
  'aws/elasticache': 'aws/aws-elasticache.svg',
  'aws/opensearch': 'aws/aws-opensearch-service.svg',
  'aws/cognito': 'aws/aws-cognito.svg',
  'aws/appsync': 'aws/aws-appsync.svg',
  'aws/cloudmap': 'aws/aws-cloud-map.svg',
  'aws/appconfig': 'aws/aws-appconfig.svg',
  'aws/backup': 'aws/aws-backup.svg',
  'aws/cloudtrail': 'aws/aws-cloudtrail.svg',
  'aws/config': 'aws/aws-config.svg',
  'aws/resourcegroups': 'aws/aws-management-governance.svg',
  'aws/cloudcontrol': 'aws/aws-cloud-control-api.svg',
  'aws/inspector2': 'aws/aws-inspector.svg',
  'aws/organizations': 'aws/aws-organizations.svg',
  'aws/account': 'aws/aws-account.svg',
  'aws/bedrock': 'aws/aws-bedrock.svg',
  'aws/iot': 'aws/aws-iot-core.svg',
  'aws/scheduler': 'aws/aws-eventbridge.svg',
  'aws/transfer': 'aws/aws-transfer-family.svg',
  'aws/batch': 'aws/aws-batch.svg',
  'aws/dsql': 'aws/aws-aurora.svg',
  'aws/rdsdata': 'aws/aws-rds.svg',
  'aws/s3tables': 'aws/aws-simple-storage-service.svg',
  'aws/s3files': 'aws/aws-simple-storage-service.svg',
  'aws/waf': 'aws/aws-waf.svg',

  'azure/blob': 'azure/azure-storage-container.svg',
  'azure/resourcegroups': 'azure/azure-resource-groups.svg',
  'azure/keyvault': 'azure/azure-key-vaults.svg',
  'azure/vnet': 'azure/azure-virtual-networks.svg',
  'azure/acr': 'azure/azure-container-registries.svg',
  'azure/functions': 'azure/azure-function-apps.svg',
  'azure/aks': 'azure/azure-kubernetes-services.svg',

  'gcp/storage': 'gcp/gcp-cloud-storage.svg',
  'gcp/pubsub': 'gcp/gcp-pubsub.svg',
  'gcp/firestore': 'gcp/gcp-firestore.svg',
  'gcp/secretmanager': 'gcp/gcp-secret-manager.svg',
  'gcp/run': 'gcp/gcp-cloud-run.svg',
  'gcp/sql': 'gcp/gcp-cloud-sql.svg',
  'gcp/gke': 'gcp/gcp-google-kubernetes-engine.svg',
})

// Registry/resource aliases occasionally returned by provider APIs. They are
// not canonical catalog entries, but should render with the same official mark.
const SERVICE_ICON_ALIASES = Object.freeze({
  'azure/storage': SERVICE_ICON_FILE['azure/blob'],
  'azure/network': SERVICE_ICON_FILE['azure/vnet'],
  'azure/containerregistry': SERVICE_ICON_FILE['azure/acr'],
  'gcp/cloudsql': SERVICE_ICON_FILE['gcp/sql'],
  'gcp/cloudrun': SERVICE_ICON_FILE['gcp/run'],
})

function serviceKey(provider, service) {
  return `${String(provider || '').trim().toLowerCase()}/${String(service || '').trim().toLowerCase()}`
}

export function serviceIconFile(provider, service) {
  const key = serviceKey(provider, service)
  return SERVICE_ICON_FILE[key] || SERVICE_ICON_ALIASES[key] || null
}

export function serviceIconPath(provider, service) {
  const file = serviceIconFile(provider, service)
  return file ? `${DATADEF_ICON_ROOT}/${file}` : null
}
