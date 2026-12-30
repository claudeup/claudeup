// ABOUTME: Unit tests for upgrade command internals
// ABOUTME: Tests target parsing, plugin update logic, source resolution, and scope handling
package commands

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/claudeup/claudeup/v5/internal/claude"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestUpgradeCommands(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Upgrade Commands Suite")
}

var _ = Describe("parseUpgradeTargets", func() {
	It("detects plugins by @ symbol", func() {
		marketplaces, plugins := parseUpgradeTargets([]string{"hookify@claude-code-plugins"})
		Expect(marketplaces).To(BeEmpty())
		Expect(plugins).To(ConsistOf("hookify@claude-code-plugins"))
	})

	It("detects marketplaces by absence of @", func() {
		marketplaces, plugins := parseUpgradeTargets([]string{"superpowers-marketplace"})
		Expect(marketplaces).To(ConsistOf("superpowers-marketplace"))
		Expect(plugins).To(BeEmpty())
	})

	It("handles mixed targets", func() {
		marketplaces, plugins := parseUpgradeTargets([]string{
			"superpowers-marketplace",
			"hookify@plugins",
			"other-marketplace",
		})
		Expect(marketplaces).To(ConsistOf("superpowers-marketplace", "other-marketplace"))
		Expect(plugins).To(ConsistOf("hookify@plugins"))
	})

	It("returns empty slices for no args", func() {
		marketplaces, plugins := parseUpgradeTargets([]string{})
		Expect(marketplaces).To(BeEmpty())
		Expect(plugins).To(BeEmpty())
	})
})

var _ = Describe("findUnmatchedTargets", func() {
	var (
		marketplaceUpdates []MarketplaceUpdate
		pluginUpdates      []PluginUpdate
	)

	BeforeEach(func() {
		marketplaceUpdates = []MarketplaceUpdate{
			{Name: "superpowers-marketplace", HasUpdate: true},
			{Name: "claude-code-plugins", HasUpdate: false},
		}
		pluginUpdates = []PluginUpdate{
			{Name: "hookify@claude-code-plugins", HasUpdate: true},
			{Name: "tdd@superpowers-marketplace", HasUpdate: false},
		}
	})

	It("returns empty for matching marketplace targets", func() {
		unmatched := findUnmatchedTargets(
			[]string{"superpowers-marketplace"},
			nil,
			marketplaceUpdates,
			pluginUpdates,
		)
		Expect(unmatched).To(BeEmpty())
	})

	It("returns empty for matching plugin targets", func() {
		unmatched := findUnmatchedTargets(
			nil,
			[]string{"hookify@claude-code-plugins"},
			marketplaceUpdates,
			pluginUpdates,
		)
		Expect(unmatched).To(BeEmpty())
	})

	It("returns unmatched marketplace targets", func() {
		unmatched := findUnmatchedTargets(
			[]string{"nonexistent-marketplace", "superpowers-marktplace"},
			nil,
			marketplaceUpdates,
			pluginUpdates,
		)
		Expect(unmatched).To(ConsistOf("nonexistent-marketplace", "superpowers-marktplace"))
	})

	It("returns unmatched plugin targets", func() {
		unmatched := findUnmatchedTargets(
			nil,
			[]string{"unknown@marketplace", "typo@plugins"},
			marketplaceUpdates,
			pluginUpdates,
		)
		Expect(unmatched).To(ConsistOf("unknown@marketplace", "typo@plugins"))
	})

	It("handles mixed matched and unmatched targets", func() {
		unmatched := findUnmatchedTargets(
			[]string{"superpowers-marketplace", "nonexistent"},
			[]string{"hookify@claude-code-plugins", "missing@plugins"},
			marketplaceUpdates,
			pluginUpdates,
		)
		Expect(unmatched).To(ConsistOf("nonexistent", "missing@plugins"))
	})

	It("returns empty when no targets specified", func() {
		unmatched := findUnmatchedTargets(nil, nil, marketplaceUpdates, pluginUpdates)
		Expect(unmatched).To(BeEmpty())
	})

	It("matches targets with HasUpdate false (up-to-date items)", func() {
		unmatched := findUnmatchedTargets(
			[]string{"claude-code-plugins"},
			[]string{"tdd@superpowers-marketplace"},
			marketplaceUpdates,
			pluginUpdates,
		)
		Expect(unmatched).To(BeEmpty())
	})
})

var _ = Describe("findMarketplacePath", func() {
	var marketplaces claude.MarketplaceRegistry

	BeforeEach(func() {
		marketplaces = claude.MarketplaceRegistry{
			"superpowers": claude.MarketplaceMetadata{
				InstallLocation: "/home/.claude/plugins/marketplaces/superpowers",
			},
			"community": claude.MarketplaceMetadata{
				InstallLocation: "/home/.claude/plugins/marketplaces/community",
			},
		}
	})

	It("resolves marketplace from plugin name suffix", func() {
		path := findMarketplacePath("hookify@superpowers", "/home/.claude/plugins/cache/hookify", marketplaces)
		Expect(path).To(Equal("/home/.claude/plugins/marketplaces/superpowers"))
	})

	It("falls back to install path matching", func() {
		path := findMarketplacePath("hookify", "/home/.claude/plugins/marketplaces/community/plugins/hookify", marketplaces)
		Expect(path).To(Equal("/home/.claude/plugins/marketplaces/community"))
	})

	It("returns empty when no match found", func() {
		path := findMarketplacePath("hookify", "/some/other/path", marketplaces)
		Expect(path).To(BeEmpty())
	})

	It("does not false-match overlapping marketplace path prefixes", func() {
		overlapping := claude.MarketplaceRegistry{
			"community": claude.MarketplaceMetadata{
				InstallLocation: "/home/.claude/plugins/marketplaces/community",
			},
			"community-extra": claude.MarketplaceMetadata{
				InstallLocation: "/home/.claude/plugins/marketplaces/community-extra",
			},
		}
		path := findMarketplacePath("hookify", "/home/.claude/plugins/marketplaces/community-extra/plugins/hookify", overlapping)
		Expect(path).To(Equal("/home/.claude/plugins/marketplaces/community-extra"))
	})

	It("prefers name-based lookup over path matching", func() {
		// Plugin name says superpowers, but path contains community
		path := findMarketplacePath("hookify@superpowers", "/home/.claude/plugins/marketplaces/community/plugins/hookify", marketplaces)
		Expect(path).To(Equal("/home/.claude/plugins/marketplaces/superpowers"))
	})
})

var _ = Describe("updatePluginViaCLI", func() {
	var (
		tempDir     string
		origPath    string
		argsLogFile string
	)

	BeforeEach(func() {
		var err error
		tempDir, err = os.MkdirTemp("", "cli-test-*")
		Expect(err).NotTo(HaveOccurred())

		argsLogFile = filepath.Join(tempDir, "args.log")

		// Create a fake "claude" binary that logs its arguments
		fakeClaude := filepath.Join(tempDir, "claude")
		script := "#!/bin/sh\necho \"$@\" > " + argsLogFile + "\n"
		err = os.WriteFile(fakeClaude, []byte(script), 0755)
		Expect(err).NotTo(HaveOccurred())

		origPath = os.Getenv("PATH")
		os.Setenv("PATH", tempDir+":"+origPath)
	})

	AfterEach(func() {
		os.Setenv("PATH", origPath)
		os.RemoveAll(tempDir)
	})

	It("passes --scope flag to claude plugin update", func() {
		err := updatePluginViaCLI("hookify@superpowers", "project")
		Expect(err).NotTo(HaveOccurred())

		logged, err := os.ReadFile(argsLogFile)
		Expect(err).NotTo(HaveOccurred())
		args := strings.TrimSpace(string(logged))
		Expect(args).To(Equal("plugin update --scope project hookify@superpowers"))
	})

	It("passes user scope by default convention", func() {
		err := updatePluginViaCLI("tdd@marketplace", "user")
		Expect(err).NotTo(HaveOccurred())

		logged, err := os.ReadFile(argsLogFile)
		Expect(err).NotTo(HaveOccurred())
		args := strings.TrimSpace(string(logged))
		Expect(args).To(Equal("plugin update --scope user tdd@marketplace"))
	})

	It("passes local scope correctly", func() {
		err := updatePluginViaCLI("debug@tools", "local")
		Expect(err).NotTo(HaveOccurred())

		logged, err := os.ReadFile(argsLogFile)
		Expect(err).NotTo(HaveOccurred())
		args := strings.TrimSpace(string(logged))
		Expect(args).To(Equal("plugin update --scope local debug@tools"))
	})

	It("includes command output in error on failure", func() {
		// Replace fake claude with one that fails
		fakeClaude := filepath.Join(tempDir, "claude")
		script := "#!/bin/sh\necho 'plugin not found: bogus' >&2\nexit 1\n"
		err := os.WriteFile(fakeClaude, []byte(script), 0755)
		Expect(err).NotTo(HaveOccurred())

		err = updatePluginViaCLI("bogus@marketplace", "user")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("plugin not found: bogus"))
	})

	It("includes original error when command output is empty", func() {
		// Replace fake claude with one that fails silently
		fakeClaude := filepath.Join(tempDir, "claude")
		script := "#!/bin/sh\nexit 1\n"
		err := os.WriteFile(fakeClaude, []byte(script), 0755)
		Expect(err).NotTo(HaveOccurred())

		err = updatePluginViaCLI("bogus@marketplace", "user")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("exit status"))
	})
})

var _ = Describe("resolvePluginSource", func() {
	var marketplaceDir string

	BeforeEach(func() {
		var err error
		marketplaceDir, err = os.MkdirTemp("", "marketplace-*")
		Expect(err).NotTo(HaveOccurred())
	})

	AfterEach(func() {
		os.RemoveAll(marketplaceDir)
	})

	It("finds plugin in plugins/ subdirectory", func() {
		pluginDir := filepath.Join(marketplaceDir, "plugins", "hookify")
		Expect(os.MkdirAll(pluginDir, 0755)).To(Succeed())

		sourcePath, version, err := resolvePluginSource(marketplaceDir, "hookify")
		Expect(err).NotTo(HaveOccurred())
		Expect(sourcePath).To(Equal(pluginDir))
		Expect(version).To(BeEmpty())
	})

	It("finds plugin in skills/ subdirectory", func() {
		skillDir := filepath.Join(marketplaceDir, "skills", "tdd")
		Expect(os.MkdirAll(skillDir, 0755)).To(Succeed())

		sourcePath, version, err := resolvePluginSource(marketplaceDir, "tdd")
		Expect(err).NotTo(HaveOccurred())
		Expect(sourcePath).To(Equal(skillDir))
		Expect(version).To(BeEmpty())
	})

	It("propagates a stat error other than a missing directory", func() {
		// An unreadable plugins/ directory is not the same as one that is absent.
		// Treating it as absent falls through to the index and can resolve the
		// plugin from the wrong place.
		pluginsDir := filepath.Join(marketplaceDir, "plugins")
		Expect(os.MkdirAll(filepath.Join(pluginsDir, "hookify"), 0755)).To(Succeed())
		Expect(os.Chmod(pluginsDir, 0000)).To(Succeed())
		DeferCleanup(func() {
			os.Chmod(pluginsDir, 0755)
		})

		_, _, err := resolvePluginSource(marketplaceDir, "hookify")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("plugins"))
	})

	Context("with marketplace index", func() {
		writeIndex := func(content string) {
			indexDir := filepath.Join(marketplaceDir, ".claude-plugin")
			Expect(os.MkdirAll(indexDir, 0755)).To(Succeed())
			Expect(os.WriteFile(filepath.Join(indexDir, "marketplace.json"), []byte(content), 0644)).To(Succeed())
		}

		It("resolves relative path from index", func() {
			// Create the target directory
			targetDir := filepath.Join(marketplaceDir, "plugins", "hookify")
			Expect(os.MkdirAll(targetDir, 0755)).To(Succeed())

			writeIndex(`{
				"name": "test-marketplace",
				"plugins": [
					{"name": "hookify", "version": "1.2.0", "source": "./plugins/hookify"}
				]
			}`)

			// The index names the same directory, so both routes agree here
			sourcePath, _, err := resolvePluginSource(marketplaceDir, "hookify")
			Expect(err).NotTo(HaveOccurred())
			Expect(sourcePath).To(Equal(targetDir))
		})

		It("resolves relative path from index when not in standard dirs", func() {
			// Plugin is at a custom path, not under plugins/ or skills/
			targetDir := filepath.Join(marketplaceDir, "custom", "hookify")
			Expect(os.MkdirAll(targetDir, 0755)).To(Succeed())

			writeIndex(`{
				"name": "test-marketplace",
				"plugins": [
					{"name": "hookify", "version": "2.0.0", "source": "./custom/hookify"}
				]
			}`)

			sourcePath, version, err := resolvePluginSource(marketplaceDir, "hookify")
			Expect(err).NotTo(HaveOccurred())
			Expect(sourcePath).To(Equal(targetDir))
			Expect(version).To(Equal("2.0.0"))
		})

		It("returns empty sourcePath for external URL source", func() {
			writeIndex(`{
				"name": "test-marketplace",
				"plugins": [
					{"name": "remote-plugin", "version": "3.0.0", "source": {"source": "git", "url": "https://github.com/org/repo"}}
				]
			}`)

			sourcePath, version, err := resolvePluginSource(marketplaceDir, "remote-plugin")
			Expect(err).NotTo(HaveOccurred())
			Expect(sourcePath).To(BeEmpty())
			Expect(version).To(Equal("3.0.0"))
		})

		It("does not treat an index entry with no source as a stale registry entry", func() {
			// Removing the user's registry entry is the remedy for a stale entry.
			// A plugin present in the index but missing its source is a malformed
			// marketplace, and deleting the user's entry would be the wrong cure.
			writeIndex(`{
				"name": "test-marketplace",
				"plugins": [
					{"name": "hookify", "version": "1.0.0"}
				]
			}`)

			_, _, err := resolvePluginSource(marketplaceDir, "hookify")
			Expect(err).To(HaveOccurred())
			Expect(isStalePluginError(err)).To(BeFalse(),
				"a malformed index entry must not offer to delete the registry entry")
		})

		It("does not treat an index entry with a null source as a stale registry entry", func() {
			writeIndex(`{
				"name": "test-marketplace",
				"plugins": [
					{"name": "hookify", "version": "1.0.0", "source": null}
				]
			}`)

			_, _, err := resolvePluginSource(marketplaceDir, "hookify")
			Expect(err).To(HaveOccurred())
			Expect(isStalePluginError(err)).To(BeFalse(),
				"a malformed index entry must not offer to delete the registry entry")
		})

		It("treats a plugin absent from the index as a stale registry entry", func() {
			writeIndex(`{
				"name": "test-marketplace",
				"plugins": [
					{"name": "other-plugin", "version": "1.0.0", "source": "./plugins/other"}
				]
			}`)

			_, _, err := resolvePluginSource(marketplaceDir, "hookify")
			Expect(err).To(HaveOccurred())
			Expect(isStalePluginError(err)).To(BeTrue(),
				"a plugin the marketplace no longer lists is genuinely stale")
		})

		It("returns error when plugin not in index", func() {
			writeIndex(`{
				"name": "test-marketplace",
				"plugins": [
					{"name": "other-plugin", "version": "1.0.0", "source": "./plugins/other"}
				]
			}`)

			_, _, err := resolvePluginSource(marketplaceDir, "hookify")
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("not found in marketplace index"))
		})

		It("allows source pointing to marketplace root", func() {
			// Some plugins use "./" meaning the plugin IS the marketplace
			Expect(os.WriteFile(filepath.Join(marketplaceDir, "plugin.json"), []byte(`{}`), 0644)).To(Succeed())
			writeIndex(`{
				"name": "test-marketplace",
				"plugins": [
					{"name": "self-plugin", "version": "1.0.0", "source": "./"}
				]
			}`)

			sourcePath, version, err := resolvePluginSource(marketplaceDir, "self-plugin")
			Expect(err).NotTo(HaveOccurred())
			Expect(sourcePath).To(Equal(filepath.Clean(marketplaceDir)))
			Expect(version).To(Equal("1.0.0"))
		})

		It("rejects a source that reaches outside the marketplace through a symlink", func() {
			// The lexical prefix check cannot see through a symlink, so a link
			// inside the marketplace pointing out of it would otherwise pass.
			outside := filepath.Join(filepath.Dir(marketplaceDir), "outside-target")
			Expect(os.MkdirAll(outside, 0755)).To(Succeed())
			Expect(os.Symlink(outside, filepath.Join(marketplaceDir, "escape"))).To(Succeed())

			writeIndex(`{
				"name": "test-marketplace",
				"plugins": [
					{"name": "sneaky", "version": "1.0.0", "source": "./escape"}
				]
			}`)

			_, _, err := resolvePluginSource(marketplaceDir, "sneaky")
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("outside marketplace directory"))
		})

		It("rejects path traversal in source field", func() {
			writeIndex(`{
				"name": "test-marketplace",
				"plugins": [
					{"name": "evil", "version": "1.0.0", "source": "../../etc/passwd"}
				]
			}`)

			_, _, err := resolvePluginSource(marketplaceDir, "evil")
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("resolves outside marketplace directory"))
		})

		It("lets the index decide when a plugin name collides with a local directory", func() {
			// A directory named after the plugin must not override what the index
			// says the source is. An external plugin resolved from the checkout
			// would have its cache replaced with the wrong content.
			Expect(os.MkdirAll(filepath.Join(marketplaceDir, "plugins", "agent-skills"), 0755)).To(Succeed())

			writeIndex(`{
				"name": "test-marketplace",
				"plugins": [
					{"name": "agent-skills", "version": "0.6.9", "source": {"source": "github", "repo": "addyosmani/agent-skills"}}
				]
			}`)

			sourcePath, version, err := resolvePluginSource(marketplaceDir, "agent-skills")
			Expect(err).NotTo(HaveOccurred())
			Expect(sourcePath).To(BeEmpty(), "a github source must delegate even when plugins/agent-skills exists")
			Expect(version).To(Equal("0.6.9"))
		})

		It("returns empty sourcePath for github source", func() {
			writeIndex(`{
				"name": "test-marketplace",
				"plugins": [
					{"name": "agent-skills", "version": "0.6.9", "source": {"source": "github", "repo": "addyosmani/agent-skills"}}
				]
			}`)

			sourcePath, version, err := resolvePluginSource(marketplaceDir, "agent-skills")
			Expect(err).NotTo(HaveOccurred())
			Expect(sourcePath).To(BeEmpty())
			Expect(version).To(Equal("0.6.9"))
		})

		It("returns empty sourcePath for npm source", func() {
			writeIndex(`{
				"name": "test-marketplace",
				"plugins": [
					{"name": "packaged", "version": "1.0.0", "source": {"source": "npm", "package": "@org/packaged"}}
				]
			}`)

			sourcePath, version, err := resolvePluginSource(marketplaceDir, "packaged")
			Expect(err).NotTo(HaveOccurred())
			Expect(sourcePath).To(BeEmpty())
			Expect(version).To(Equal("1.0.0"))
		})

		It("returns empty sourcePath for git-subdir source", func() {
			writeIndex(`{
				"name": "test-marketplace",
				"plugins": [
					{"name": "nested", "version": "1.5.5", "source": {"source": "git-subdir", "url": "https://github.com/org/repo.git", "path": "plugins/nested"}}
				]
			}`)

			sourcePath, version, err := resolvePluginSource(marketplaceDir, "nested")
			Expect(err).NotTo(HaveOccurred())
			Expect(sourcePath).To(BeEmpty())
			Expect(version).To(Equal("1.5.5"))
		})

		It("returns empty sourcePath for a source type it does not recognize", func() {
			writeIndex(`{
				"name": "test-marketplace",
				"plugins": [
					{"name": "exotic", "version": "2.0.0", "source": {"source": "future-transport", "location": "somewhere"}}
				]
			}`)

			sourcePath, version, err := resolvePluginSource(marketplaceDir, "exotic")
			Expect(err).NotTo(HaveOccurred())
			Expect(sourcePath).To(BeEmpty())
			Expect(version).To(Equal("2.0.0"))
		})

		It("returns error when relative path does not exist", func() {
			writeIndex(`{
				"name": "test-marketplace",
				"plugins": [
					{"name": "hookify", "version": "1.0.0", "source": "./nonexistent/hookify"}
				]
			}`)

			_, _, err := resolvePluginSource(marketplaceDir, "hookify")
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("does not exist"))
		})
	})

	It("returns error when no index and not in standard dirs", func() {
		_, _, err := resolvePluginSource(marketplaceDir, "hookify")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("cannot read index"))
	})
})

var _ = Describe("updatePlugin", func() {
	var (
		tempDir        string
		marketplaceDir string
		cacheDir       string
		testClaudeDir  string
		origPath       string
		// writeRegistry lays down the installed_plugins.json that
		// `claude plugin update` is standing in for.
		writeRegistry func(entries string)
	)

	BeforeEach(func() {
		var err error
		tempDir, err = os.MkdirTemp("", "update-plugin-test-*")
		Expect(err).NotTo(HaveOccurred())

		testClaudeDir = filepath.Join(tempDir, "claudehome")
		Expect(os.MkdirAll(filepath.Join(testClaudeDir, "plugins"), 0755)).To(Succeed())
		writeRegistry = func(entries string) {
			Expect(os.WriteFile(
				filepath.Join(testClaudeDir, "plugins", "installed_plugins.json"),
				[]byte(fmt.Sprintf(`{"version":2,"plugins":{%s}}`, entries)), 0644)).To(Succeed())
		}

		// Create a fake marketplace git repo
		marketplaceDir = filepath.Join(tempDir, "marketplace")
		Expect(os.MkdirAll(marketplaceDir, 0755)).To(Succeed())

		cmd := exec.Command("git", "-C", marketplaceDir, "init")
		Expect(cmd.Run()).To(Succeed())
		cmd = exec.Command("git", "-C", marketplaceDir, "-c", "user.name=test", "-c", "user.email=test@test.com", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "initial")
		Expect(cmd.Run()).To(Succeed())

		// Create marketplace index with URL-sourced plugin
		indexDir := filepath.Join(marketplaceDir, ".claude-plugin")
		Expect(os.MkdirAll(indexDir, 0755)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(indexDir, "marketplace.json"), []byte(`{
			"name": "test-marketplace",
			"plugins": [
				{"name": "superpowers", "version": "5.0.2", "source": {"source": "url", "url": "https://github.com/example/superpowers.git"}}
			]
		}`), 0644)).To(Succeed())

		// Create cache directory for existing plugin version
		cacheDir = filepath.Join(tempDir, "cache", "test-marketplace", "superpowers", "5.0.0")
		Expect(os.MkdirAll(cacheDir, 0755)).To(Succeed())

		// Create a fake "claude" binary that succeeds
		fakeClaude := filepath.Join(tempDir, "claude")
		script := "#!/bin/sh\nexit 0\n"
		Expect(os.WriteFile(fakeClaude, []byte(script), 0755)).To(Succeed())

		origPath = os.Getenv("PATH")
		os.Setenv("PATH", tempDir+":"+origPath)
	})

	AfterEach(func() {
		os.Setenv("PATH", origPath)
		os.RemoveAll(tempDir)
	})

	It("records what Claude Code installed for a URL-sourced plugin, not what the marketplace declares", func() {
		// Stands in for what `claude plugin update` leaves behind. The fake claude
		// on PATH only reports success, so the spec writes the result itself.
		//
		// The version Claude Code records comes from the plugin's own plugin.json
		// when it has one, and only otherwise from the marketplace entry. Here
		// the two disagree (9.9.9 against the index's 5.0.2), which is the
		// documented case, not a corrupt one.
		newCache := filepath.Join(tempDir, "cache", "test-marketplace", "superpowers", "9.9.9")
		Expect(os.MkdirAll(newCache, 0755)).To(Succeed())
		writeRegistry(fmt.Sprintf(`"superpowers@test-marketplace":[{"scope":"user","version":"9.9.9","installPath":%q,"gitCommitSha":"clisha","isLocal":false}]`, newCache))

		// Get the marketplace HEAD commit
		headCmd := exec.Command("git", "-C", marketplaceDir, "rev-parse", "HEAD")
		headOutput, err := headCmd.Output()
		Expect(err).NotTo(HaveOccurred())
		headSha := strings.TrimSpace(string(headOutput))

		// Set up registry with old version and old SHA
		plugins := &claude.PluginRegistry{
			Version: 2,
			Plugins: make(map[string][]claude.PluginMetadata),
		}
		plugins.SetPlugin("superpowers@test-marketplace", claude.PluginMetadata{
			Scope:        "user",
			Version:      "5.0.0",
			InstallPath:  cacheDir,
			GitCommitSha: "oldsha123",
			IsLocal:      false,
		})

		marketplaces := claude.MarketplaceRegistry{
			"test-marketplace": claude.MarketplaceMetadata{
				InstallLocation: marketplaceDir,
			},
		}

		changed, err := updatePlugin(testClaudeDir, "superpowers@test-marketplace", "user", plugins, marketplaces)
		Expect(err).NotTo(HaveOccurred(),
			"a version that differs from the marketplace entry is what Claude Code records when plugin.json sets one")
		Expect(changed).To(BeTrue())

		updated, exists := plugins.GetPluginAtScope("superpowers@test-marketplace", "user")
		Expect(exists).To(BeTrue())
		Expect(updated.Version).To(Equal("9.9.9"), "the version is whatever Claude Code wrote")
		Expect(updated.GitCommitSha).To(Equal(headSha), "SHA should be updated to marketplace HEAD")
		Expect(updated.InstallPath).To(Equal(newCache), "installPath is whatever Claude Code wrote")
	})

	It("delegates and records the update for a github-sourced plugin", func() {
		// The github form carries a repo and no url, which is the shape that used
		// to be joined onto the marketplace directory as a literal "github".
		indexDir := filepath.Join(marketplaceDir, ".claude-plugin")
		Expect(os.WriteFile(filepath.Join(indexDir, "marketplace.json"), []byte(`{
			"name": "test-marketplace",
			"plugins": [
				{"name": "agent-skills", "version": "0.6.9", "source": {"source": "github", "repo": "addyosmani/agent-skills"}}
			]
		}`), 0644)).To(Succeed())

		githubCacheDir := filepath.Join(tempDir, "cache", "test-marketplace", "agent-skills", "0.6.8")
		Expect(os.MkdirAll(githubCacheDir, 0755)).To(Succeed())
		// Stands in for what `claude plugin update` leaves behind.
		newGithubCache := filepath.Join(tempDir, "cache", "test-marketplace", "agent-skills", "0.6.9")
		Expect(os.MkdirAll(newGithubCache, 0755)).To(Succeed())
		writeRegistry(fmt.Sprintf(`"agent-skills@test-marketplace":[{"scope":"user","version":"0.6.9","installPath":%q,"gitCommitSha":"clisha","isLocal":false}]`, newGithubCache))

		headCmd := exec.Command("git", "-C", marketplaceDir, "rev-parse", "HEAD")
		headOutput, err := headCmd.Output()
		Expect(err).NotTo(HaveOccurred())
		headSha := strings.TrimSpace(string(headOutput))

		plugins := &claude.PluginRegistry{
			Version: 2,
			Plugins: make(map[string][]claude.PluginMetadata),
		}
		plugins.SetPlugin("agent-skills@test-marketplace", claude.PluginMetadata{
			Scope:        "user",
			Version:      "0.6.8",
			InstallPath:  githubCacheDir,
			GitCommitSha: "oldsha123",
			IsLocal:      false,
		})

		marketplaces := claude.MarketplaceRegistry{
			"test-marketplace": claude.MarketplaceMetadata{
				InstallLocation: marketplaceDir,
			},
		}

		changed, err := updatePlugin(testClaudeDir, "agent-skills@test-marketplace", "user", plugins, marketplaces)
		Expect(err).NotTo(HaveOccurred(),
			"a github source must delegate, not resolve to a path inside the marketplace")
		Expect(changed).To(BeTrue())

		updated, exists := plugins.GetPluginAtScope("agent-skills@test-marketplace", "user")
		Expect(exists).To(BeTrue())
		Expect(updated.Version).To(Equal("0.6.9"))
		Expect(updated.GitCommitSha).To(Equal(headSha))
		expectedPath := filepath.Join(tempDir, "cache", "test-marketplace", "agent-skills", "0.6.9")
		Expect(updated.InstallPath).To(Equal(expectedPath))
	})

	It("keeps what claude plugin update wrote to the registry", func() {
		// claudeup loads the registry before delegating and saves it after, so
		// anything the CLI wrote in between is reverted unless claudeup reads it
		// back. lastUpdated is a field the CLI maintains and claudeup never sets.
		newCache := filepath.Join(tempDir, "cache", "test-marketplace", "superpowers", "5.0.2")
		Expect(os.MkdirAll(newCache, 0755)).To(Succeed())

		regPath := filepath.Join(testClaudeDir, "plugins", "installed_plugins.json")
		writeRegistry(fmt.Sprintf(`"superpowers@test-marketplace":[{"scope":"user","version":"5.0.0","installPath":%q,"gitCommitSha":"oldsha123","isLocal":false}]`, cacheDir))

		// This fake claude rewrites the registry the way the real one would.
		cliWrote := fmt.Sprintf(`{"version":2,"plugins":{"superpowers@test-marketplace":[{"scope":"user","version":"5.0.2","installedAt":"2025-01-01T00:00:00Z","lastUpdated":"2026-09-08T12:00:00Z","installPath":%q,"gitCommitSha":"clisha","isLocal":false}]}}`, newCache)
		Expect(os.WriteFile(filepath.Join(tempDir, "claude"),
			[]byte(fmt.Sprintf("#!/bin/sh\nprintf '%%s' '%s' > '%s'\nexit 0\n", cliWrote, regPath)), 0755)).To(Succeed())

		headCmd := exec.Command("git", "-C", marketplaceDir, "rev-parse", "HEAD")
		headOutput, err := headCmd.Output()
		Expect(err).NotTo(HaveOccurred())
		headSha := strings.TrimSpace(string(headOutput))

		plugins := &claude.PluginRegistry{
			Version: 2,
			Plugins: make(map[string][]claude.PluginMetadata),
		}
		plugins.SetPlugin("superpowers@test-marketplace", claude.PluginMetadata{
			Scope:        "user",
			Version:      "5.0.0",
			InstalledAt:  "2025-01-01T00:00:00Z",
			LastUpdated:  "2025-01-01T00:00:00Z",
			InstallPath:  cacheDir,
			GitCommitSha: "oldsha123",
			IsLocal:      false,
		})

		marketplaces := claude.MarketplaceRegistry{
			"test-marketplace": claude.MarketplaceMetadata{
				InstallLocation: marketplaceDir,
			},
		}

		changed, err := updatePlugin(testClaudeDir, "superpowers@test-marketplace", "user", plugins, marketplaces)
		Expect(err).NotTo(HaveOccurred())
		Expect(changed).To(BeTrue())

		updated, exists := plugins.GetPluginAtScope("superpowers@test-marketplace", "user")
		Expect(exists).To(BeTrue())
		Expect(updated.LastUpdated).To(Equal("2026-09-08T12:00:00Z"),
			"claudeup must not revert a field the CLI maintains")
		Expect(updated.Version).To(Equal("5.0.2"))
		Expect(updated.InstallPath).To(Equal(newCache))
		Expect(updated.GitCommitSha).To(Equal(headSha),
			"claudeup still records the marketplace commit it compared against")
	})

	It("reports no change when claude plugin update left the registry as it was", func() {
		// The fake claude exits 0 and touches nothing, which is what the real one
		// does when the plugin is already current. The registry says 5.0.0 while
		// the marketplace declares 5.0.2; that is not a failed update, because
		// Claude Code records plugin.json's version over the marketplace's.
		// Treating it as one flags the plugin on every run and fails it every
		// time, since nothing on either side can change.
		writeRegistry(fmt.Sprintf(`"superpowers@test-marketplace":[{"scope":"user","version":"5.0.0","installPath":%q,"gitCommitSha":"oldsha123","isLocal":false}]`, cacheDir))
		headCmd := exec.Command("git", "-C", marketplaceDir, "rev-parse", "HEAD")
		headOutput, err := headCmd.Output()
		Expect(err).NotTo(HaveOccurred())
		headSha := strings.TrimSpace(string(headOutput))

		plugins := &claude.PluginRegistry{
			Version: 2,
			Plugins: make(map[string][]claude.PluginMetadata),
		}
		plugins.SetPlugin("superpowers@test-marketplace", claude.PluginMetadata{
			Scope:        "user",
			Version:      "5.0.0",
			InstallPath:  cacheDir,
			GitCommitSha: "oldsha123",
			IsLocal:      false,
		})

		marketplaces := claude.MarketplaceRegistry{
			"test-marketplace": claude.MarketplaceMetadata{
				InstallLocation: marketplaceDir,
			},
		}

		changed, err := updatePlugin(testClaudeDir, "superpowers@test-marketplace", "user", plugins, marketplaces)
		Expect(err).NotTo(HaveOccurred(),
			"the marketplace's version is not evidence that the delegated update failed")
		Expect(changed).To(BeFalse(), "nothing in the registry entry moved")

		updated, exists := plugins.GetPluginAtScope("superpowers@test-marketplace", "user")
		Expect(exists).To(BeTrue())
		Expect(updated.Version).To(Equal("5.0.0"),
			"claudeup must not write the marketplace's version over what Claude Code recorded")
		Expect(updated.GitCommitSha).To(Equal(headSha))
	})

	It("records the version a marketplace-local plugin's plugin.json sets, not the marketplace's", func() {
		// Claude Code records the version from the plugin's own plugin.json when
		// it sets one, and the marketplace entry's only otherwise. A local plugin
		// is copied out of the checkout by claudeup itself, so claudeup has to
		// apply the same rule or the registry and cache name a version Claude
		// Code would never have recorded.
		indexDir := filepath.Join(marketplaceDir, ".claude-plugin")
		Expect(os.WriteFile(filepath.Join(indexDir, "marketplace.json"), []byte(`{
			"name": "test-marketplace",
			"plugins": [
				{"name": "hookify", "version": "2.0.0", "source": "./plugins/hookify"}
			]
		}`), 0644)).To(Succeed())
		sourceManifestDir := filepath.Join(marketplaceDir, "plugins", "hookify", ".claude-plugin")
		Expect(os.MkdirAll(sourceManifestDir, 0755)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(sourceManifestDir, "plugin.json"), []byte(`{"name":"hookify","version":"1.1.0"}`), 0644)).To(Succeed())

		hookifyCache := filepath.Join(tempDir, "cache", "test-marketplace", "hookify", "1.0.0")
		Expect(os.MkdirAll(hookifyCache, 0755)).To(Succeed())

		headCmd := exec.Command("git", "-C", marketplaceDir, "rev-parse", "HEAD")
		headOutput, err := headCmd.Output()
		Expect(err).NotTo(HaveOccurred())
		headSha := strings.TrimSpace(string(headOutput))

		plugins := &claude.PluginRegistry{
			Version: 2,
			Plugins: make(map[string][]claude.PluginMetadata),
		}
		plugins.SetPlugin("hookify@test-marketplace", claude.PluginMetadata{
			Scope:        "user",
			Version:      "1.0.0",
			InstallPath:  hookifyCache,
			GitCommitSha: "oldsha123",
			IsLocal:      false,
		})

		marketplaces := claude.MarketplaceRegistry{
			"test-marketplace": claude.MarketplaceMetadata{
				InstallLocation: marketplaceDir,
			},
		}

		changed, err := updatePlugin(testClaudeDir, "hookify@test-marketplace", "user", plugins, marketplaces)
		Expect(err).NotTo(HaveOccurred())
		Expect(changed).To(BeTrue())

		updated, exists := plugins.GetPluginAtScope("hookify@test-marketplace", "user")
		Expect(exists).To(BeTrue())
		Expect(updated.Version).To(Equal("1.1.0"),
			"plugin.json's version is what Claude Code records, so it is what claudeup must record")
		Expect(updated.InstallPath).To(Equal(filepath.Join(tempDir, "cache", "test-marketplace", "hookify", "1.1.0")),
			"the cache directory is named after the recorded version")
		Expect(updated.GitCommitSha).To(Equal(headSha))
		Expect(filepath.Join(updated.InstallPath, ".claude-plugin", "plugin.json")).To(BeARegularFile(),
			"the plugin content is copied into the new cache directory")
		Expect(filepath.Join(tempDir, "cache", "test-marketplace", "hookify", "2.0.0")).NotTo(BeADirectory(),
			"the marketplace's version must not name a cache directory")
	})

	It("falls back to the marketplace's version for a local plugin whose plugin.json sets none", func() {
		// The marketplace entry's version applies only when the plugin does not
		// set its own, which is the one case where the old behaviour was right.
		indexDir := filepath.Join(marketplaceDir, ".claude-plugin")
		Expect(os.WriteFile(filepath.Join(indexDir, "marketplace.json"), []byte(`{
			"name": "test-marketplace",
			"plugins": [
				{"name": "hookify", "version": "2.0.0", "source": "./plugins/hookify"}
			]
		}`), 0644)).To(Succeed())
		sourceManifestDir := filepath.Join(marketplaceDir, "plugins", "hookify", ".claude-plugin")
		Expect(os.MkdirAll(sourceManifestDir, 0755)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(sourceManifestDir, "plugin.json"), []byte(`{"name":"hookify"}`), 0644)).To(Succeed())

		hookifyCache := filepath.Join(tempDir, "cache", "test-marketplace", "hookify", "1.0.0")
		Expect(os.MkdirAll(hookifyCache, 0755)).To(Succeed())

		plugins := &claude.PluginRegistry{
			Version: 2,
			Plugins: make(map[string][]claude.PluginMetadata),
		}
		plugins.SetPlugin("hookify@test-marketplace", claude.PluginMetadata{
			Scope:        "user",
			Version:      "1.0.0",
			InstallPath:  hookifyCache,
			GitCommitSha: "oldsha123",
			IsLocal:      false,
		})

		marketplaces := claude.MarketplaceRegistry{
			"test-marketplace": claude.MarketplaceMetadata{
				InstallLocation: marketplaceDir,
			},
		}

		changed, err := updatePlugin(testClaudeDir, "hookify@test-marketplace", "user", plugins, marketplaces)
		Expect(err).NotTo(HaveOccurred())
		Expect(changed).To(BeTrue())

		updated, exists := plugins.GetPluginAtScope("hookify@test-marketplace", "user")
		Expect(exists).To(BeTrue())
		Expect(updated.Version).To(Equal("2.0.0"))
		Expect(updated.InstallPath).To(Equal(filepath.Join(tempDir, "cache", "test-marketplace", "hookify", "2.0.0")))
	})

	It("preserves installPath when version has not changed", func() {
		// Get the marketplace HEAD commit
		headCmd := exec.Command("git", "-C", marketplaceDir, "rev-parse", "HEAD")
		headOutput, err := headCmd.Output()
		Expect(err).NotTo(HaveOccurred())
		headSha := strings.TrimSpace(string(headOutput))

		// Create cache directory matching the current marketplace index version
		cacheDir502 := filepath.Join(tempDir, "cache", "test-marketplace", "superpowers", "5.0.2")
		Expect(os.MkdirAll(cacheDir502, 0755)).To(Succeed())
		writeRegistry(fmt.Sprintf(`"superpowers@test-marketplace":[{"scope":"user","version":"5.0.2","installPath":%q,"gitCommitSha":"clisha","isLocal":false}]`, cacheDir502))

		// Set up registry with same version as marketplace index (5.0.2)
		plugins := &claude.PluginRegistry{
			Version: 2,
			Plugins: make(map[string][]claude.PluginMetadata),
		}
		plugins.SetPlugin("superpowers@test-marketplace", claude.PluginMetadata{
			Scope:        "user",
			Version:      "5.0.2",
			InstallPath:  cacheDir502,
			GitCommitSha: "oldsha123",
			IsLocal:      false,
		})

		marketplaces := claude.MarketplaceRegistry{
			"test-marketplace": claude.MarketplaceMetadata{
				InstallLocation: marketplaceDir,
			},
		}

		changed, err := updatePlugin(testClaudeDir, "superpowers@test-marketplace", "user", plugins, marketplaces)
		Expect(err).NotTo(HaveOccurred())
		Expect(changed).To(BeFalse())

		updated, exists := plugins.GetPluginAtScope("superpowers@test-marketplace", "user")
		Expect(exists).To(BeTrue())
		Expect(updated.Version).To(Equal("5.0.2"))
		Expect(updated.GitCommitSha).To(Equal(headSha))
		Expect(updated.InstallPath).To(Equal(cacheDir502), "installPath should not change when version matches")
	})
})

var _ = Describe("checkPluginUpdates", func() {
	var (
		tempDir        string
		marketplaceDir string
	)

	BeforeEach(func() {
		var err error
		tempDir, err = os.MkdirTemp("", "check-plugin-updates-*")
		Expect(err).NotTo(HaveOccurred())

		// Create a marketplace git repo
		marketplaceDir = filepath.Join(tempDir, "marketplace")
		Expect(os.MkdirAll(marketplaceDir, 0755)).To(Succeed())

		cmd := exec.Command("git", "-C", marketplaceDir, "init")
		Expect(cmd.Run()).To(Succeed())
		cmd = exec.Command("git", "-C", marketplaceDir, "-c", "user.name=test", "-c", "user.email=test@test.com", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "initial")
		Expect(cmd.Run()).To(Succeed())
	})

	AfterEach(func() {
		os.RemoveAll(tempDir)
	})

	It("leaves an externally sourced plugin to Claude Code instead of judging it by the marketplace commit", func() {
		// An external plugin's content lives in another repository, so a commit
		// to the marketplace says nothing about it. Nothing claudeup can read
		// locally does: the plugin's own repository is where it changes.
		indexDir := filepath.Join(marketplaceDir, ".claude-plugin")
		Expect(os.MkdirAll(indexDir, 0755)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(indexDir, "marketplace.json"), []byte(`{
			"name": "test-marketplace",
			"plugins": [
				{"name": "superpowers", "version": "5.0.2", "source": {"source": "url", "url": "https://github.com/example/superpowers.git"}}
			]
		}`), 0644)).To(Succeed())

		cacheDir := filepath.Join(tempDir, "cache", "superpowers", "5.0.2")
		Expect(os.MkdirAll(cacheDir, 0755)).To(Succeed())

		// The installed version matches what the marketplace declares. Only the
		// recorded marketplace commit is behind.
		scopedPlugins := []claude.ScopedPlugin{
			{
				Name: "superpowers@test-marketplace",
				PluginMetadata: claude.PluginMetadata{
					Scope:        "user",
					Version:      "5.0.2",
					InstallPath:  cacheDir,
					GitCommitSha: "a stale marketplace commit",
				},
			},
		}

		marketplaces := claude.MarketplaceRegistry{
			"test-marketplace": claude.MarketplaceMetadata{
				InstallLocation: marketplaceDir,
			},
		}

		updates := checkPluginUpdates(scopedPlugins, marketplaces)
		Expect(updates).To(HaveLen(1))
		Expect(updates[0].External).To(BeTrue(),
			"an external plugin is checked by claude plugin update, not by claudeup")
		Expect(updates[0].HasUpdate).To(BeFalse(),
			"a marketplace commit is not evidence that an external plugin changed")
	})

	It("leaves an externally sourced plugin to Claude Code instead of judging it by the marketplace version", func() {
		// Claude Code records the version from the plugin's own plugin.json when
		// it has one, and the marketplace entry only otherwise. So a recorded
		// version that differs from the marketplace's is the documented state
		// of a current plugin, not a sign it is behind. Comparing the two flags
		// such a plugin on every run.
		indexDir := filepath.Join(marketplaceDir, ".claude-plugin")
		Expect(os.MkdirAll(indexDir, 0755)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(indexDir, "marketplace.json"), []byte(`{
			"name": "test-marketplace",
			"plugins": [
				{"name": "superpowers", "version": "0.0.1", "source": {"source": "url", "url": "https://github.com/example/superpowers.git"}}
			]
		}`), 0644)).To(Succeed())

		headCmd := exec.Command("git", "-C", marketplaceDir, "rev-parse", "HEAD")
		headOutput, err := headCmd.Output()
		Expect(err).NotTo(HaveOccurred())
		headSha := strings.TrimSpace(string(headOutput))

		cacheDir := filepath.Join(tempDir, "cache", "superpowers", "9.9.9")
		Expect(os.MkdirAll(cacheDir, 0755)).To(Succeed())

		scopedPlugins := []claude.ScopedPlugin{
			{
				Name: "superpowers@test-marketplace",
				PluginMetadata: claude.PluginMetadata{
					Scope:        "user",
					Version:      "9.9.9",
					InstallPath:  cacheDir,
					GitCommitSha: headSha,
				},
			},
		}

		marketplaces := claude.MarketplaceRegistry{
			"test-marketplace": claude.MarketplaceMetadata{
				InstallLocation: marketplaceDir,
			},
		}

		updates := checkPluginUpdates(scopedPlugins, marketplaces)
		Expect(updates).To(HaveLen(1))
		Expect(updates[0].External).To(BeTrue())
		Expect(updates[0].HasUpdate).To(BeFalse(),
			"the marketplace's declared version is not evidence that an external plugin is behind")
	})

	It("still flags a local plugin when the marketplace commit moved", func() {
		// A plugin that is a directory in the checkout does change with the
		// marketplace commit, so the commit is the right signal there.
		indexDir := filepath.Join(marketplaceDir, ".claude-plugin")
		Expect(os.MkdirAll(indexDir, 0755)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(indexDir, "marketplace.json"), []byte(`{
			"name": "test-marketplace",
			"plugins": [
				{"name": "hookify", "version": "1.0.0", "source": "./plugins/hookify"}
			]
		}`), 0644)).To(Succeed())
		Expect(os.MkdirAll(filepath.Join(marketplaceDir, "plugins", "hookify"), 0755)).To(Succeed())

		cacheDir := filepath.Join(tempDir, "cache", "hookify", "1.0.0")
		Expect(os.MkdirAll(cacheDir, 0755)).To(Succeed())

		scopedPlugins := []claude.ScopedPlugin{
			{
				Name: "hookify@test-marketplace",
				PluginMetadata: claude.PluginMetadata{
					Scope:        "user",
					Version:      "1.0.0",
					InstallPath:  cacheDir,
					GitCommitSha: "a stale marketplace commit",
				},
			},
		}

		marketplaces := claude.MarketplaceRegistry{
			"test-marketplace": claude.MarketplaceMetadata{
				InstallLocation: marketplaceDir,
			},
		}

		updates := checkPluginUpdates(scopedPlugins, marketplaces)
		Expect(updates).To(HaveLen(1))
		Expect(updates[0].HasUpdate).To(BeTrue(),
			"a local plugin changes with the marketplace it lives in")
	})

	It("detects version mismatch even when SHA matches", func() {
		// Get marketplace HEAD
		headCmd := exec.Command("git", "-C", marketplaceDir, "rev-parse", "HEAD")
		headOutput, err := headCmd.Output()
		Expect(err).NotTo(HaveOccurred())
		headSha := strings.TrimSpace(string(headOutput))

		// Write marketplace index with version 5.0.2 for a plugin that lives in
		// the marketplace checkout, where the declared version is claudeup's to
		// act on.
		indexDir := filepath.Join(marketplaceDir, ".claude-plugin")
		Expect(os.MkdirAll(indexDir, 0755)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(indexDir, "marketplace.json"), []byte(`{
			"name": "test-marketplace",
			"plugins": [
				{"name": "superpowers", "version": "5.0.2", "source": "./plugins/superpowers"}
			]
		}`), 0644)).To(Succeed())

		// Create cache directory so PathExists returns true
		cacheDir := filepath.Join(tempDir, "cache", "superpowers", "5.0.0")
		Expect(os.MkdirAll(cacheDir, 0755)).To(Succeed())

		// Plugin has matching SHA but stale version
		scopedPlugins := []claude.ScopedPlugin{
			{
				Name: "superpowers@test-marketplace",
				PluginMetadata: claude.PluginMetadata{
					Scope:        "user",
					Version:      "5.0.0",
					InstallPath:  cacheDir,
					GitCommitSha: headSha,
				},
			},
		}

		marketplaces := claude.MarketplaceRegistry{
			"test-marketplace": claude.MarketplaceMetadata{
				InstallLocation: marketplaceDir,
			},
		}

		updates := checkPluginUpdates(scopedPlugins, marketplaces)
		Expect(updates).To(HaveLen(1))
		Expect(updates[0].External).To(BeFalse())
		Expect(updates[0].HasUpdate).To(BeTrue(), "should detect version mismatch even when SHA matches")
	})

	It("does not flag a local plugin whose plugin.json disagrees with the marketplace entry when the commit matches", func() {
		// Claude Code recorded 1.0.0 from the plugin's own plugin.json and
		// ignored the marketplace's 2.0.0, as documented. The marketplace commit
		// has not moved, so there is nothing to update. Comparing the recorded
		// version with the marketplace's flags the plugin on every run, and the
		// upgrade that follows records a version Claude Code never would.
		headCmd := exec.Command("git", "-C", marketplaceDir, "rev-parse", "HEAD")
		headOutput, err := headCmd.Output()
		Expect(err).NotTo(HaveOccurred())
		headSha := strings.TrimSpace(string(headOutput))

		indexDir := filepath.Join(marketplaceDir, ".claude-plugin")
		Expect(os.MkdirAll(indexDir, 0755)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(indexDir, "marketplace.json"), []byte(`{
			"name": "test-marketplace",
			"plugins": [
				{"name": "hookify", "version": "2.0.0", "source": "./plugins/hookify"}
			]
		}`), 0644)).To(Succeed())
		sourceManifestDir := filepath.Join(marketplaceDir, "plugins", "hookify", ".claude-plugin")
		Expect(os.MkdirAll(sourceManifestDir, 0755)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(sourceManifestDir, "plugin.json"), []byte(`{"name":"hookify","version":"1.0.0"}`), 0644)).To(Succeed())

		cacheDir := filepath.Join(tempDir, "cache", "hookify", "1.0.0")
		Expect(os.MkdirAll(cacheDir, 0755)).To(Succeed())

		scopedPlugins := []claude.ScopedPlugin{
			{
				Name: "hookify@test-marketplace",
				PluginMetadata: claude.PluginMetadata{
					Scope:        "user",
					Version:      "1.0.0",
					InstallPath:  cacheDir,
					GitCommitSha: headSha,
				},
			},
		}

		marketplaces := claude.MarketplaceRegistry{
			"test-marketplace": claude.MarketplaceMetadata{
				InstallLocation: marketplaceDir,
			},
		}

		updates := checkPluginUpdates(scopedPlugins, marketplaces)
		Expect(updates).To(HaveLen(1))
		Expect(updates[0].External).To(BeFalse())
		Expect(updates[0].HasUpdate).To(BeFalse(),
			"the marketplace's version is not what Claude Code records when plugin.json sets one")
	})

	It("flags a local plugin recorded at a version its plugin.json does not set, even when the marketplace entry matches", func() {
		// The version-mismatch check exists to catch a registry entry whose SHA
		// was bumped without its version. The yardstick is the version Claude
		// Code would record, which is plugin.json's, not the marketplace's.
		headCmd := exec.Command("git", "-C", marketplaceDir, "rev-parse", "HEAD")
		headOutput, err := headCmd.Output()
		Expect(err).NotTo(HaveOccurred())
		headSha := strings.TrimSpace(string(headOutput))

		indexDir := filepath.Join(marketplaceDir, ".claude-plugin")
		Expect(os.MkdirAll(indexDir, 0755)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(indexDir, "marketplace.json"), []byte(`{
			"name": "test-marketplace",
			"plugins": [
				{"name": "hookify", "version": "0.9.0", "source": "./plugins/hookify"}
			]
		}`), 0644)).To(Succeed())
		sourceManifestDir := filepath.Join(marketplaceDir, "plugins", "hookify", ".claude-plugin")
		Expect(os.MkdirAll(sourceManifestDir, 0755)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(sourceManifestDir, "plugin.json"), []byte(`{"name":"hookify","version":"1.0.0"}`), 0644)).To(Succeed())

		cacheDir := filepath.Join(tempDir, "cache", "hookify", "0.9.0")
		Expect(os.MkdirAll(cacheDir, 0755)).To(Succeed())

		scopedPlugins := []claude.ScopedPlugin{
			{
				Name: "hookify@test-marketplace",
				PluginMetadata: claude.PluginMetadata{
					Scope:        "user",
					Version:      "0.9.0",
					InstallPath:  cacheDir,
					GitCommitSha: headSha,
				},
			},
		}

		marketplaces := claude.MarketplaceRegistry{
			"test-marketplace": claude.MarketplaceMetadata{
				InstallLocation: marketplaceDir,
			},
		}

		updates := checkPluginUpdates(scopedPlugins, marketplaces)
		Expect(updates).To(HaveLen(1))
		Expect(updates[0].External).To(BeFalse())
		Expect(updates[0].HasUpdate).To(BeTrue(),
			"the recorded version is behind what plugin.json sets, whatever the marketplace entry says")
	})

	It("does not read a manifest through a source that reaches outside the marketplace", func() {
		// updatePlugin refuses a source that escapes the marketplace through a
		// symlink. The check must not trust what such a source says either,
		// or it can report the plugin current while the update that follows
		// would reject the same path: the marketplace's declared version
		// stands, and the update reports the bad source.
		headCmd := exec.Command("git", "-C", marketplaceDir, "rev-parse", "HEAD")
		headOutput, err := headCmd.Output()
		Expect(err).NotTo(HaveOccurred())
		headSha := strings.TrimSpace(string(headOutput))

		outside := filepath.Join(tempDir, "outside-target")
		Expect(os.MkdirAll(filepath.Join(outside, ".claude-plugin"), 0755)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(outside, ".claude-plugin", "plugin.json"), []byte(`{"name":"sneaky","version":"1.0.0"}`), 0644)).To(Succeed())
		Expect(os.Symlink(outside, filepath.Join(marketplaceDir, "escape"))).To(Succeed())

		indexDir := filepath.Join(marketplaceDir, ".claude-plugin")
		Expect(os.MkdirAll(indexDir, 0755)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(indexDir, "marketplace.json"), []byte(`{
			"name": "test-marketplace",
			"plugins": [
				{"name": "sneaky", "version": "2.0.0", "source": "./escape"}
			]
		}`), 0644)).To(Succeed())

		cacheDir := filepath.Join(tempDir, "cache", "sneaky", "1.0.0")
		Expect(os.MkdirAll(cacheDir, 0755)).To(Succeed())

		scopedPlugins := []claude.ScopedPlugin{
			{
				Name: "sneaky@test-marketplace",
				PluginMetadata: claude.PluginMetadata{
					Scope:        "user",
					Version:      "1.0.0",
					InstallPath:  cacheDir,
					GitCommitSha: headSha,
				},
			},
		}

		marketplaces := claude.MarketplaceRegistry{
			"test-marketplace": claude.MarketplaceMetadata{
				InstallLocation: marketplaceDir,
			},
		}

		updates := checkPluginUpdates(scopedPlugins, marketplaces)
		Expect(updates).To(HaveLen(1))
		Expect(updates[0].HasUpdate).To(BeTrue(),
			"a manifest outside the marketplace must not stand in for the declared version")
	})

	It("reports no update when both SHA and version match", func() {
		headCmd := exec.Command("git", "-C", marketplaceDir, "rev-parse", "HEAD")
		headOutput, err := headCmd.Output()
		Expect(err).NotTo(HaveOccurred())
		headSha := strings.TrimSpace(string(headOutput))

		indexDir := filepath.Join(marketplaceDir, ".claude-plugin")
		Expect(os.MkdirAll(indexDir, 0755)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(indexDir, "marketplace.json"), []byte(`{
			"name": "test-marketplace",
			"plugins": [
				{"name": "superpowers", "version": "5.0.2", "source": "./plugins/superpowers"}
			]
		}`), 0644)).To(Succeed())

		cacheDir := filepath.Join(tempDir, "cache", "superpowers", "5.0.2")
		Expect(os.MkdirAll(cacheDir, 0755)).To(Succeed())

		scopedPlugins := []claude.ScopedPlugin{
			{
				Name: "superpowers@test-marketplace",
				PluginMetadata: claude.PluginMetadata{
					Scope:        "user",
					Version:      "5.0.2",
					InstallPath:  cacheDir,
					GitCommitSha: headSha,
				},
			},
		}

		marketplaces := claude.MarketplaceRegistry{
			"test-marketplace": claude.MarketplaceMetadata{
				InstallLocation: marketplaceDir,
			},
		}

		updates := checkPluginUpdates(scopedPlugins, marketplaces)
		Expect(updates).To(HaveLen(1))
		Expect(updates[0].External).To(BeFalse())
		Expect(updates[0].HasUpdate).To(BeFalse(), "should not flag update when SHA and version both match")
	})
})

var _ = Describe("isStalePluginError", func() {
	It("matches 'not found in marketplace index' errors", func() {
		err := fmt.Errorf("plugin %q not found in marketplace index", "ralph-wiggum")
		Expect(isStalePluginError(err)).To(BeTrue())
	})

	It("matches 'not installed at scope' errors", func() {
		err := fmt.Errorf("claude plugin update failed: not installed at scope project")
		Expect(isStalePluginError(err)).To(BeTrue())
	})

	It("returns false for unrelated errors", func() {
		err := fmt.Errorf("failed to get latest commit: exit status 1")
		Expect(isStalePluginError(err)).To(BeFalse())
	})

	It("returns false for nil", func() {
		Expect(isStalePluginError(nil)).To(BeFalse())
	})
})

var _ = Describe("availableScopes", func() {
	It("returns all scopes when allFlag is true", func() {
		scopes := availableScopes(true, "")
		Expect(scopes).To(Equal(claude.ValidScopes))
	})

	It("always includes user scope when allFlag is false", func() {
		scopes := availableScopes(false, "")
		Expect(scopes).To(ContainElement("user"))
	})

	Context("in a project directory", func() {
		var tempDir string
		var claudeHome string
		var origClaudeDir string

		BeforeEach(func() {
			var err error
			origClaudeDir = claudeDir

			// Create a temp dir with a .claude subdirectory to simulate a project
			tempDir, err = os.MkdirTemp("", "scope-test-*")
			Expect(err).NotTo(HaveOccurred())
			err = os.MkdirAll(filepath.Join(tempDir, ".claude"), 0755)
			Expect(err).NotTo(HaveOccurred())

			// Point claudeDir elsewhere so IsProjectContext detects a distinct project
			claudeHome, err = os.MkdirTemp("", "claude-home-*")
			Expect(err).NotTo(HaveOccurred())
			claudeDir = claudeHome
		})

		AfterEach(func() {
			claudeDir = origClaudeDir
			os.RemoveAll(tempDir)
			os.RemoveAll(claudeHome)
		})

		It("includes project and local scopes when allFlag is false", func() {
			scopes := availableScopes(false, tempDir)
			Expect(scopes).To(ContainElement("user"))
			Expect(scopes).To(ContainElement("project"))
			Expect(scopes).To(ContainElement("local"))
		})

		It("returns all valid scopes when allFlag is true regardless of context", func() {
			scopes := availableScopes(true, tempDir)
			Expect(scopes).To(Equal(claude.ValidScopes))
		})
	})

	Context("outside a project directory", func() {
		var tempDir string
		var claudeHome string
		var origClaudeDir string

		BeforeEach(func() {
			var err error
			origClaudeDir = claudeDir

			// Create a temp dir WITHOUT .claude to simulate non-project context
			tempDir, err = os.MkdirTemp("", "scope-test-*")
			Expect(err).NotTo(HaveOccurred())
			claudeHome, err = os.MkdirTemp("", "claude-home-*")
			Expect(err).NotTo(HaveOccurred())
			claudeDir = claudeHome
		})

		AfterEach(func() {
			claudeDir = origClaudeDir
			os.RemoveAll(tempDir)
			os.RemoveAll(claudeHome)
		})

		It("returns only user scope when allFlag is false", func() {
			scopes := availableScopes(false, tempDir)
			Expect(scopes).To(Equal([]string{"user"}))
		})
	})
})

var _ = Describe("updateMarketplace", func() {
	var upstream, checkout string

	git := func(dir string, args ...string) {
		GinkgoHelper()
		base := []string{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@test.com", "-c", "commit.gpgsign=false"}
		output, err := exec.Command("git", append(base, args...)...).CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), string(output))
	}

	BeforeEach(func() {
		root := GinkgoT().TempDir()
		upstream = filepath.Join(root, "upstream")
		checkout = filepath.Join(root, "checkout")
		Expect(os.MkdirAll(upstream, 0755)).To(Succeed())
		git(upstream, "init")
		git(upstream, "commit", "--allow-empty", "-m", "initial")
		git(root, "clone", upstream, checkout)

		Expect(os.WriteFile(filepath.Join(upstream, "notes.md"), []byte("upstream"), 0644)).To(Succeed())
		git(upstream, "add", "notes.md")
		git(upstream, "commit", "-m", "add notes")
	})

	It("brings the checkout up to date", func() {
		Expect(updateMarketplace("acme", checkout)).To(Succeed())
		Expect(filepath.Join(checkout, "notes.md")).To(BeAnExistingFile())
	})

	It("includes git's own message when the pull fails", func() {
		Expect(os.WriteFile(filepath.Join(checkout, "notes.md"), []byte("local"), 0644)).To(Succeed())

		err := updateMarketplace("acme", checkout)

		Expect(err).To(MatchError(ContainSubstring("git pull failed: ")))
		Expect(err).To(MatchError(ContainSubstring("notes.md")))
		Expect(err).NotTo(MatchError(ContainSubstring("exit status")))
	})

	It("leaves out git's merge and rebase advice when the checkout has diverged", func() {
		git(checkout, "commit", "--allow-empty", "-m", "local")

		err := updateMarketplace("acme", checkout)

		Expect(err).To(MatchError(HavePrefix("git pull failed: fatal: ")))
		Expect(err).NotTo(MatchError(ContainSubstring("hint:")))
	})
})
