package cloudctx

import (
	"context"
	"testing"
)

func TestSelectionAndValidation(t *testing.T) {
	ctx := With(context.Background(), "EU-West-1", "AWS-US-GOV")
	if got := Region(ctx, "us-east-1"); got != "eu-west-1" {
		t.Fatalf("region = %q", got)
	}
	if got := Partition(ctx, "aws"); got != "aws-us-gov" {
		t.Fatalf("partition = %q", got)
	}
	if !ValidRegion("us-gov-west-1") || ValidRegion("../bad") {
		t.Fatal("region validation mismatch")
	}
	if !ValidPartition("aws-cn") || ValidPartition("other") {
		t.Fatal("partition validation mismatch")
	}
}
