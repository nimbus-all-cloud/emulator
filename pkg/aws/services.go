// Package aws implements the AWS service emulations of SPEC §5:
// S3 (REST-XML), SQS, SNS (with SQS fan-out), DynamoDB (JSON protocol),
// Lambda (REST 2015-03-31, Docker→local→simulated invoke chain), IAM, STS,
// EC2, ECS, EKS, RDS (Docker postgres/mysql with simulated fallback),
// Secrets Manager, CloudWatch Logs, WAFv2, ECR, KMS, SSM, EventBridge,
// Kinesis, CloudWatch Metrics, and Step Functions.
//
// Wire-protocol summary:
//   - Query protocol (form POST + Action=, XML responses): sqs, sns, iam,
//     sts, ec2, rds — each registers "/" on its own mux; the gateway router
//     disambiguates via the Action= name (or SigV4 credential scope).
//   - JSON protocol (X-Amz-Target): dynamodb, ecs, secretsmanager, logs,
//     wafv2, ecr, kms, ssm, events, kinesis, stepfunctions.
//   - Query protocol (CloudWatch 2010-08-01): cloudwatch.
//   - REST-XML: s3 (broad "/" patterns; path + virtual-host style).
//   - REST JSON: lambda (/2015-03-31/functions...) and eks (/clusters...).
//
// Every service calls RegisterResource/DeregisterResource on create/delete.
// ECS, EKS, and WAFv2 use the shared resource row as canonical state; the
// remaining stateful services also own service-specific tables.
package aws

import (
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

// Services returns every AWS emulation service for the gateway registry
// (SPEC §3.5). Query-protocol services register before S3 so the router's
// Action= dispatch resolves them first; S3 is the path-style fallback.
func Services(d gateway.Deps) []gateway.Service {
	services := []gateway.Service{
		newS3(d),
		newSQS(d),
		newSNS(d),
		newDynamoDB(d),
		newLambda(d),
		newIAM(d),
		newSTS(d),
		newEC2(d),
		newECS(d),
		newEKS(d),
		newRDS(d),
		newSecretsManager(d),
		newCloudWatchLogs(d),
		newWAFv2(d),
		newECR(d),
		newKMS(d),
		newSSM(d),
		newEventBridge(d),
		newKinesis(d),
		newCloudWatch(d),
		newStepFunctions(d),
	}
	return append(services, newExtendedAWSServices(d)...)
}
