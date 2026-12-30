// ABOUTME: Concurrent execution engine for profile apply operations
// ABOUTME: Handles parallel marketplace/plugin installs with progress tracking
package profile

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/claudeup/claudeup/v5/internal/claude"
	"github.com/claudeup/claudeup/v5/internal/secrets"
	"github.com/claudeup/claudeup/v5/internal/ui"
)

// ConcurrentApplyOptions configures concurrent apply behavior
type ConcurrentApplyOptions struct {
	ClaudeDir string
	Scope     string // "user", "project", "local"
	Reinstall bool   // Force reinstall even if already installed
	Output    io.Writer
	Executor  CommandExecutor
	// SecretChain is used to check MCP server secrets before `claude mcp add`
	// runs, so a missing or unexported one is reported as a warning. The
	// values are never passed to the CLI; args carry ${KEY} placeholders
	// that Claude Code expands at launch. nil skips the check.
	SecretChain *secrets.Chain
}

// ConcurrentApplyResult contains results from concurrent apply
type ConcurrentApplyResult struct {
	MarketplacesInstalled []string
	MarketplacesSkipped   []string
	PluginsInstalled      []string
	PluginsSkipped        []string
	MCPServersInstalled   []string
	MCPServersSkipped     []string // MCP servers skipped (already configured)
	Warnings              []error  // Non-fatal pre-operation notices (e.g. load failures with fallback)
	Errors                []error  // Actual install/operation failures
}

// ApplyConcurrently installs marketplaces and plugins concurrently with progress tracking
func ApplyConcurrently(profile *Profile, opts ConcurrentApplyOptions) (*ConcurrentApplyResult, error) {
	if opts.Output == nil {
		opts.Output = os.Stdout
	}

	result := &ConcurrentApplyResult{}

	// Load current state to determine what needs installing.
	// Errors fall back to empty state so all profile items are treated as new.
	currentMarketplaces, err := claude.LoadMarketplaces(opts.ClaudeDir)
	if err != nil {
		result.Warnings = append(result.Warnings, fmt.Errorf("could not read installed marketplaces (treating as empty): %w", err))
		currentMarketplaces = make(claude.MarketplaceRegistry)
	}

	currentPlugins, err := claude.LoadPlugins(opts.ClaudeDir)
	if err != nil {
		result.Warnings = append(result.Warnings, fmt.Errorf("could not read installed plugins (treating as empty): %w", err))
		currentPlugins = &claude.PluginRegistry{Plugins: make(map[string][]claude.PluginMetadata)}
	}

	// Filter marketplaces - skip already installed unless reinstall
	var marketplacesToInstall []Marketplace
	for _, m := range profile.Marketplaces {
		key := marketplaceKey(m)
		if opts.Reinstall || !currentMarketplaces.MarketplaceExists(key) {
			marketplacesToInstall = append(marketplacesToInstall, m)
		} else {
			result.MarketplacesSkipped = append(result.MarketplacesSkipped, key)
		}
	}

	// Filter plugins - skip built-in ones, and already installed unless reinstall
	var pluginsToInstall []string
	for _, plugin := range profile.Plugins {
		if !claude.IsBuiltinPlugin(plugin) && (opts.Reinstall || !currentPlugins.PluginExistsAtScope(plugin, opts.Scope)) {
			pluginsToInstall = append(pluginsToInstall, plugin)
		} else {
			result.PluginsSkipped = append(result.PluginsSkipped, plugin)
		}
	}

	// Create progress tracker
	tracker := ui.NewProgressTracker(ui.TrackerConfig{
		Phases: []string{"Marketplaces", "Plugins", "MCP Servers"},
		Window: 5,
	})
	tracker.SetPhaseTotals("Marketplaces", len(marketplacesToInstall), len(profile.Marketplaces))
	tracker.SetPhaseTotals("Plugins", len(pluginsToInstall), len(profile.Plugins))
	tracker.SetPhaseTotals("MCP Servers", len(profile.MCPServers), len(profile.MCPServers))

	// Initial render
	tracker.Render(opts.Output)

	// Phase 1: Install marketplaces sequentially (must complete before Phase 2).
	// Marketplaces provide the plugin registries that Claude CLI uses to resolve
	// plugin names like "backend-development@claude-code-workflows". If we install
	// plugins before their marketplace is registered, Claude CLI won't find them.
	if len(marketplacesToInstall) > 0 {
		marketplaceJobs := make([]Job, len(marketplacesToInstall))
		for i, m := range marketplacesToInstall {
			key := marketplaceKey(m)
			marketplaceJobs[i] = Job{
				Name: key,
				Type: "marketplace",
				Execute: func() error {
					_, err := opts.Executor.RunWithOutput("plugin", "marketplace", "add", key)
					return err
				},
			}
		}

		jobResults := RunWorkerPoolWithCallback(marketplaceJobs, DefaultWorkers, func(jr JobResult) {
			tracker.RecordResult("Marketplaces", ui.ItemResult{
				Name:    jr.Name,
				Success: jr.Success,
				Error:   errorString(jr.Error),
			})
			tracker.RenderUpdate(opts.Output, "Marketplaces", ui.ItemResult{
				Name:    jr.Name,
				Success: jr.Success,
				Error:   errorString(jr.Error),
			})
		})

		for _, jr := range jobResults {
			if jr.Success {
				result.MarketplacesInstalled = append(result.MarketplacesInstalled, jr.Name)
			} else {
				result.Errors = append(result.Errors, fmt.Errorf("marketplace %s: %w", jr.Name, jr.Error))
			}
		}
	}

	// Phase 2: Install plugins and MCP servers concurrently.
	// These have no dependencies on each other and can be installed in parallel
	// using the worker pool. The worker pool limits concurrency to DefaultWorkers
	// (currently 4) to avoid overwhelming the Claude CLI or network.
	pluginJobs := make([]Job, len(pluginsToInstall))
	for i, plugin := range pluginsToInstall {
		args := []string{"plugin", "install"}
		if opts.Scope != "" && opts.Scope != "user" {
			args = append(args, "--scope", opts.Scope)
		}
		args = append(args, plugin)

		pluginJobs[i] = Job{
			Name: plugin,
			Type: "plugin",
			Execute: func() error {
				_, err := opts.Executor.RunWithOutput(args...)
				return err
			},
		}
	}

	// MCP server jobs (can run in parallel with plugins). Secrets are checked
	// here, before the jobs run, so warnings are appended from a single
	// goroutine. The values are never passed on: the args carry ${KEY}
	// placeholders that Claude Code expands at launch.
	mcpJobs := make([]Job, len(profile.MCPServers))
	for i, mcp := range profile.MCPServers {
		mcpCopy := mcp
		if opts.Scope != "" && opts.Scope != "user" {
			mcpCopy.Scope = opts.Scope
		}
		result.Warnings = append(result.Warnings, checkMCPSecrets(mcpCopy, opts.SecretChain)...)
		args := buildMCPAddArgs(mcpCopy)

		mcpJobs[i] = Job{
			Name: mcp.Name,
			Type: "mcp",
			Execute: func() error {
				output, err := opts.Executor.RunWithOutput(args...)
				return checkMCPAlreadyExists(output, err)
			},
		}
	}

	// Combine plugin and MCP jobs for concurrent execution
	allPhase2Jobs := append(pluginJobs, mcpJobs...)

	if len(allPhase2Jobs) > 0 {
		jobResults := RunWorkerPoolWithCallback(allPhase2Jobs, DefaultWorkers, func(jr JobResult) {
			phase := "Plugins"
			if jr.Type == "mcp" {
				phase = "MCP Servers"
			}
			tracker.RecordResult(phase, ui.ItemResult{
				Name:    jr.Name,
				Success: jr.Success,
				Error:   errorString(jr.Error),
			})
			tracker.RenderUpdate(opts.Output, phase, ui.ItemResult{
				Name:    jr.Name,
				Success: jr.Success,
				Error:   errorString(jr.Error),
			})
		})

		for _, jr := range jobResults {
			if jr.Type == "plugin" {
				if jr.Success {
					result.PluginsInstalled = append(result.PluginsInstalled, jr.Name)
				} else {
					result.Errors = append(result.Errors, fmt.Errorf("plugin %s: %w", jr.Name, jr.Error))
				}
			} else if jr.Type == "mcp" {
				if jr.Success {
					result.MCPServersInstalled = append(result.MCPServersInstalled, jr.Name)
				} else if errors.Is(jr.Error, errMCPAlreadyExists) {
					result.MCPServersSkipped = append(result.MCPServersSkipped, jr.Name)
				} else {
					result.Errors = append(result.Errors, fmt.Errorf("mcp %s: %w", jr.Name, jr.Error))
				}
			}
		}
	}

	// Finish progress display
	tracker.Finish(opts.Output)

	return result, nil
}

// errorString returns error string or empty if nil
func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
