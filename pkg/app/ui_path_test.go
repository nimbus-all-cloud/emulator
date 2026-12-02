package app

import "testing"

func TestUIPathIncludesBundledServiceIcons(t *testing.T) {
	for _, target := range []string{
		"/service-icons/aws/aws-simple-storage-service.svg",
		"/service-icons/azure/azure-kubernetes-services.svg",
		"/service-icons/gcp/gcp-google-kubernetes-engine.svg",
	} {
		if !isUIPath(target) {
			t.Errorf("isUIPath(%q) = false, want true", target)
		}
	}
}

func TestUIPathDoesNotClaimProviderLookalikes(t *testing.T) {
	for _, target := range []string{"/service-icons", "/service-icons-malicious/file.svg"} {
		if isUIPath(target) {
			t.Errorf("isUIPath(%q) = true, want false", target)
		}
	}
}
