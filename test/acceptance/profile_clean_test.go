// ABOUTME: Acceptance tests for scope-aware config drift cleanup with profile clean command
// ABOUTME: Tests drift detection and cleanup for plugins across project and local scopes
package acceptance

import (
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/claudeup/claudeup/v5/test/helpers"
)

var _ = Describe("Profile clean command for config drift", func() {
	var (
		env        *helpers.TestEnv
		binaryPath string
		projectDir string
	)

	BeforeEach(func() {
		binaryPath = helpers.BuildBinary()
		env = helpers.NewTestEnv(binaryPath)

		projectDir = env.ProjectDir("test-project")
		err := os.MkdirAll(filepath.Join(projectDir, ".claude"), 0755)
		Expect(err).NotTo(HaveOccurred())

		// Create minimal installed_plugins.json
		installedPlugins := map[string]interface{}{
			"version": 2,
			"plugins": map[string]interface{}{},
		}
		helpers.WriteJSON(filepath.Join(env.ClaudeDir, "plugins", "installed_plugins.json"), installedPlugins)
	})

	AfterEach(func() {
		env.Cleanup()
	})

	DescribeTable("removes a plugin from user scope and keeps everything else",
		func(scopeArgs ...string) {
			env.WriteFile(env.ClaudeDir, "settings.json",
				`{"model": "opus", "enabledPlugins": {"gone@acme-marketplace": true, "kept@acme-marketplace": true}}`)

			args := append([]string{"profile", "clean", "gone@acme-marketplace"}, scopeArgs...)
			result := env.RunInDir(projectDir, args...)

			Expect(result.ExitCode).To(Equal(0), result.Combined())
			Expect(result.Stdout).To(ContainSubstring("Removed gone@acme-marketplace from user scope"))
			settings := helpers.LoadJSON(filepath.Join(env.ClaudeDir, "settings.json"))
			Expect(settings).To(HaveKeyWithValue("model", "opus"))
			Expect(settings).To(HaveKeyWithValue("enabledPlugins",
				map[string]interface{}{"kept@acme-marketplace": true}))
		},
		Entry("with --user", "--user"),
		Entry("with --scope user", "--scope", "user"),
	)

	It("asks for a scope and names all three when none is given", func() {
		result := env.RunInDir(projectDir, "profile", "clean", "gone@acme-marketplace")

		Expect(result.ExitCode).NotTo(Equal(0))
		Expect(result.Combined()).To(ContainSubstring("use --user, --project, or --local"))
	})

	// NOTE: Drift detection and cleanup tests removed during .claudeup.json simplification.
	// The .claudeup.json file no longer contains a 'plugins' field - it only stores the
	// active profile name. Drift is now detected by comparing Claude settings against the
	// profile definition (not .claudeup.json). These tests were testing obsolete behavior.
	//
	// See recovery doc: ~/.claudeup/prompts/2025-12-27-simplify-claudeup-json.md
	// Unit test coverage for the new architecture exists in internal/profile/*_test.go
})
