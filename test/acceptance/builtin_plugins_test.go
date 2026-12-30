// ABOUTME: Acceptance tests for plugins that ship inside Claude Code (@builtin)
// ABOUTME: Checks that no command reports them as enabled but not installed
package acceptance

import (
	"github.com/claudeup/claudeup/v5/test/helpers"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("built-in plugins", func() {
	var env *helpers.TestEnv

	BeforeEach(func() {
		env = helpers.NewTestEnv(binaryPath)
		// Claude Code never records a built-in plugin in installed_plugins.json
		env.CreateInstalledPlugins(map[string]interface{}{})
		env.CreateSettings(map[string]bool{
			"shipped-with-claude@builtin":     true,
			"missing-plugin@acme-marketplace": true,
		})
	})

	DescribeTable("reports only the plugin that is really missing",
		func(args ...string) {
			result := env.Run(args...)

			Expect(result.ExitCode).To(Equal(0))
			Expect(result.Stdout).To(ContainSubstring("missing-plugin@acme-marketplace"))
			Expect(result.Stdout).NotTo(ContainSubstring("shipped-with-claude@builtin"))
		},
		Entry("doctor", "doctor"),
		Entry("status", "status"),
		Entry("cleanup", "cleanup", "--dry-run"),
		Entry("plugin list", "plugin", "list"),
	)
})
