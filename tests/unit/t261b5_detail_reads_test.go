package unit_test

import "testing"

// ListPipelines returns a name, a version and dates; only the declaration says
// what runs, from which source, and to where.
func TestT261_Pipeline_ShowsWhatItDeploys(t *testing.T) {
	page, _ := t261b1Open(t, "pipeline", "acme-api-deploy")
	for path, want := range map[string][]string{
		"Stages":        {"ImagePushed", "acme/api-service", "DeployToECS", "acme-services"},
		"ArtifactStore": {"a9s-demo-healthy"},
		"RoleArn":       {"acme-ci-deploy-role"},
		"Triggers":      {"v*"},
		"Variables":     {"DEPLOY_ENV"},
	} {
		for _, w := range want {
			page.wantShown(t, path, w)
		}
	}
	regional, _ := t261b1Open(t, "pipeline", "acme-infra-pipeline")
	regional.wantShown(t, "ArtifactStores", "acme-disaster-recovery")
}
