// ABOUTME: Unit tests for plugin registry management
// ABOUTME: Tests loading, saving, and plugin operations
package claude

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginPathExists(t *testing.T) {
	// Create temp directory
	tempDir, err := os.MkdirTemp("", "claudeup-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tempDir)

	// Create test plugin directory
	pluginPath := filepath.Join(tempDir, "test-plugin")
	if err := os.MkdirAll(pluginPath, 0755); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name     string
		metadata PluginMetadata
		want     bool
	}{
		{
			name: "existing path",
			metadata: PluginMetadata{
				InstallPath: pluginPath,
			},
			want: true,
		},
		{
			name: "non-existent path",
			metadata: PluginMetadata{
				InstallPath: filepath.Join(tempDir, "non-existent"),
			},
			want: false,
		},
		{
			name: "empty path",
			metadata: PluginMetadata{
				InstallPath: "",
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.metadata.PathExists(); got != tt.want {
				t.Errorf("PathExists() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDisablePlugin(t *testing.T) {
	registry := &PluginRegistry{
		Version: 2,
		Plugins: map[string][]PluginMetadata{
			"test-plugin": {{
				Scope:   "user",
				Version: "1.0.0",
			}},
		},
	}

	// Disable existing plugin
	if !registry.DisablePlugin("test-plugin") {
		t.Error("DisablePlugin should return true for existing plugin")
	}

	// Verify plugin was removed
	if _, exists := registry.GetPluginAtScope("test-plugin", "user"); exists {
		t.Error("Plugin should be removed from registry after disable")
	}

	// Disable non-existent plugin
	if registry.DisablePlugin("non-existent") {
		t.Error("DisablePlugin should return false for non-existent plugin")
	}
}

func TestEnablePlugin(t *testing.T) {
	registry := &PluginRegistry{
		Version: 2,
		Plugins: make(map[string][]PluginMetadata),
	}

	metadata := PluginMetadata{
		Scope:       "user",
		Version:     "1.0.0",
		InstallPath: "/test/path",
	}

	// Enable plugin
	registry.EnablePlugin("test-plugin", metadata)

	// Verify plugin was added
	plugin, exists := registry.GetPluginAtScope("test-plugin", "user")
	if !exists {
		t.Error("Plugin should exist after enable")
	}

	if plugin.Version != "1.0.0" {
		t.Errorf("Expected version 1.0.0, got %s", plugin.Version)
	}

	if plugin.InstallPath != "/test/path" {
		t.Errorf("Expected path /test/path, got %s", plugin.InstallPath)
	}
}

func TestPluginExists(t *testing.T) {
	registry := &PluginRegistry{
		Version: 2,
		Plugins: map[string][]PluginMetadata{
			"existing-plugin": {{
				Scope:   "user",
				Version: "1.0.0",
			}},
		},
	}

	if !registry.PluginExistsAtAnyScope("existing-plugin") {
		t.Error("PluginExistsAtAnyScope should return true for existing plugin")
	}

	if registry.PluginExistsAtAnyScope("non-existent") {
		t.Error("PluginExistsAtAnyScope should return false for non-existent plugin")
	}
}

func TestLoadAndSavePlugins(t *testing.T) {
	// Create temp directory
	tempDir, err := os.MkdirTemp("", "claudeup-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tempDir)

	// Create plugins directory
	pluginsDir := filepath.Join(tempDir, "plugins")
	if err := os.MkdirAll(pluginsDir, 0755); err != nil {
		t.Fatal(err)
	}

	// Create test registry
	registry := &PluginRegistry{
		Version: 2,
		Plugins: map[string][]PluginMetadata{
			"test-plugin@test-marketplace": {{
				Scope:        "user",
				Version:      "1.0.0",
				InstallPath:  "/test/path",
				GitCommitSha: "abc123",
				IsLocal:      true,
			}},
		},
	}

	// Save registry
	if err := SavePlugins(tempDir, registry); err != nil {
		t.Fatal(err)
	}

	// Verify file exists
	pluginsFile := filepath.Join(tempDir, "plugins", "installed_plugins.json")
	if _, err := os.Stat(pluginsFile); errors.Is(err, fs.ErrNotExist) {
		t.Error("installed_plugins.json should exist after save")
	}

	// Load registry
	loaded, err := LoadPlugins(tempDir)
	if err != nil {
		t.Fatal(err)
	}

	// Verify loaded data
	if loaded.Version != 2 {
		t.Errorf("Expected version 2, got %d", loaded.Version)
	}

	plugin, exists := loaded.GetPluginAtScope("test-plugin@test-marketplace", "user")
	if !exists {
		t.Error("Plugin should exist in loaded registry")
	}

	if plugin.Version != "1.0.0" {
		t.Errorf("Expected version 1.0.0, got %s", plugin.Version)
	}

	if plugin.GitCommitSha != "abc123" {
		t.Errorf("Expected commit abc123, got %s", plugin.GitCommitSha)
	}
}

func TestLoadPluginsPermissionError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permission checks do not apply when running as root")
	}
	// Create a parent directory that is untraversable, making claudeDir inaccessible
	parent := t.TempDir()
	claudeDir := filepath.Join(parent, "claude")
	if err := os.MkdirAll(claudeDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(parent, 0755) // restore so TempDir cleanup can run

	_, err := LoadPlugins(claudeDir)
	if err == nil {
		t.Fatal("LoadPlugins should return error when claudeDir is inaccessible")
	}
	if errors.Is(err, fs.ErrNotExist) {
		t.Errorf("expected permission error, not ErrNotExist, got: %v", err)
	}
}

func TestLoadPluginsFilePermissionError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permission checks do not apply when running as root")
	}
	tempDir := t.TempDir()
	pluginsDir := filepath.Join(tempDir, "plugins")
	if err := os.MkdirAll(pluginsDir, 0755); err != nil {
		t.Fatal(err)
	}
	// Create an unreadable installed_plugins.json
	pluginsPath := filepath.Join(pluginsDir, "installed_plugins.json")
	if err := os.WriteFile(pluginsPath, []byte(`{"version":2,"plugins":{}}`), 0000); err != nil {
		t.Fatal(err)
	}

	_, err := LoadPlugins(tempDir)
	if err == nil {
		t.Fatal("LoadPlugins should return error for unreadable file")
	}
	if errors.Is(err, fs.ErrNotExist) {
		t.Errorf("expected permission error, not ErrNotExist, got: %v", err)
	}
	if !strings.Contains(err.Error(), "cannot read plugins from") {
		t.Errorf("expected context-wrapped error, got: %v", err)
	}
}

func TestLoadPluginsNonExistent(t *testing.T) {
	// Try to load from non-existent directory
	_, err := LoadPlugins("/non/existent/path")
	if err == nil {
		t.Error("LoadPlugins should return error for non-existent path")
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("LoadPlugins error must wrap fs.ErrNotExist so callers can use errors.Is, got: %v", err)
	}
}

func TestLoadPluginsFreshInstall(t *testing.T) {
	// Create temp directory with plugins subdirectory but no installed_plugins.json
	// This simulates a fresh Claude Code install that hasn't installed any plugins yet
	tempDir, err := os.MkdirTemp("", "claudeup-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tempDir)

	// Create plugins directory (Claude creates this on install)
	pluginsDir := filepath.Join(tempDir, "plugins")
	if err := os.MkdirAll(pluginsDir, 0755); err != nil {
		t.Fatal(err)
	}

	// Load plugins from fresh install (no installed_plugins.json yet)
	registry, err := LoadPlugins(tempDir)
	if err != nil {
		t.Fatalf("LoadPlugins should not error on fresh install, got: %v", err)
	}

	// Should return empty V2 registry
	if registry.Version != 2 {
		t.Errorf("Expected version 2, got %d", registry.Version)
	}

	if registry.Plugins == nil {
		t.Error("Plugins map should be initialized, not nil")
	}

	if len(registry.Plugins) != 0 {
		t.Errorf("Expected 0 plugins in fresh install, got %d", len(registry.Plugins))
	}
}

func TestSavePluginsInvalidPath(t *testing.T) {
	registry := &PluginRegistry{
		Version: 2,
		Plugins: make(map[string][]PluginMetadata),
	}

	// Try to save to invalid path
	err := SavePlugins("/invalid/path/that/does/not/exist", registry)
	if err == nil {
		t.Error("SavePlugins should return error for invalid path")
	}
}

func TestPluginRegistryJSONMarshaling(t *testing.T) {
	registry := &PluginRegistry{
		Version: 2,
		Plugins: map[string][]PluginMetadata{
			"test-plugin": {{
				Scope:        "user",
				Version:      "1.0.0",
				InstallPath:  "/test/path",
				GitCommitSha: "abc123",
				IsLocal:      false,
			}},
		},
	}

	// Marshal to JSON
	data, err := json.MarshalIndent(registry, "", "  ")
	if err != nil {
		t.Fatal(err)
	}

	// Unmarshal from JSON
	var loaded PluginRegistry
	if err := json.Unmarshal(data, &loaded); err != nil {
		t.Fatal(err)
	}

	// Verify data integrity
	if loaded.Version != registry.Version {
		t.Error("Version mismatch after JSON round-trip")
	}

	if len(loaded.Plugins) != len(registry.Plugins) {
		t.Error("Plugin count mismatch after JSON round-trip")
	}

	plugin, exists := loaded.GetPluginAtScope("test-plugin", "user")
	if !exists || plugin.Version != "1.0.0" {
		t.Error("Plugin version mismatch after JSON round-trip")
	}
}

func TestGetPluginAtScope(t *testing.T) {
	registry := &PluginRegistry{
		Version: 2,
		Plugins: map[string][]PluginMetadata{
			"test-plugin": {
				{Scope: "user", Version: "1.0.0"},
				{Scope: "project", Version: "2.0.0"},
			},
		},
	}

	plugin, exists := registry.GetPluginAtScope("test-plugin", "user")
	if !exists {
		t.Error("should find user-scoped instance")
	}
	if plugin.Version != "1.0.0" {
		t.Errorf("expected version 1.0.0, got %s", plugin.Version)
	}

	plugin, exists = registry.GetPluginAtScope("test-plugin", "project")
	if !exists {
		t.Error("should find project-scoped instance")
	}
	if plugin.Version != "2.0.0" {
		t.Errorf("expected version 2.0.0, got %s", plugin.Version)
	}

	_, exists = registry.GetPluginAtScope("test-plugin", "local")
	if exists {
		t.Error("should not find local-scoped instance")
	}

	_, exists = registry.GetPluginAtScope("missing", "user")
	if exists {
		t.Error("should not find non-existent plugin")
	}
}

func TestGetPluginInstances(t *testing.T) {
	registry := &PluginRegistry{
		Version: 2,
		Plugins: map[string][]PluginMetadata{
			"multi-scope": {
				{Scope: "user", Version: "1.0.0"},
				{Scope: "project", Version: "2.0.0"},
			},
			"single-scope": {
				{Scope: "user", Version: "1.0.0"},
			},
		},
	}

	instances := registry.GetPluginInstances("multi-scope")
	if len(instances) != 2 {
		t.Errorf("expected 2 instances, got %d", len(instances))
	}

	instances = registry.GetPluginInstances("single-scope")
	if len(instances) != 1 {
		t.Errorf("expected 1 instance, got %d", len(instances))
	}

	instances = registry.GetPluginInstances("missing")
	if len(instances) != 0 {
		t.Errorf("expected 0 instances, got %d", len(instances))
	}
}

func TestGetPluginsAtScopes(t *testing.T) {
	registry := &PluginRegistry{
		Version: 2,
		Plugins: map[string][]PluginMetadata{
			"plugin-a": {
				{Scope: "user", Version: "1.0.0"},
				{Scope: "project", Version: "2.0.0"},
			},
			"plugin-b": {
				{Scope: "local", Version: "3.0.0"},
			},
		},
	}

	result := registry.GetPluginsAtScopes([]string{"user"})
	if len(result) != 1 {
		t.Errorf("expected 1 result for user scope, got %d", len(result))
	}
	if result[0].Name != "plugin-a" || result[0].Version != "1.0.0" {
		t.Errorf("unexpected result: %+v", result[0])
	}

	result = registry.GetPluginsAtScopes([]string{"user", "project"})
	if len(result) != 2 {
		t.Errorf("expected 2 results for user+project, got %d", len(result))
	}

	result = registry.GetPluginsAtScopes([]string{"user", "project", "local"})
	if len(result) != 3 {
		t.Errorf("expected 3 results for all scopes, got %d", len(result))
	}

	result = registry.GetPluginsAtScopes([]string{})
	if len(result) != 0 {
		t.Errorf("expected 0 results for empty scopes, got %d", len(result))
	}
}

func TestPluginExistsAtScope(t *testing.T) {
	registry := &PluginRegistry{
		Version: 2,
		Plugins: map[string][]PluginMetadata{
			"test-plugin": {
				{Scope: "user", Version: "1.0.0"},
			},
		},
	}

	if !registry.PluginExistsAtScope("test-plugin", "user") {
		t.Error("should exist at user scope")
	}
	if registry.PluginExistsAtScope("test-plugin", "project") {
		t.Error("should not exist at project scope")
	}
	if registry.PluginExistsAtScope("missing", "user") {
		t.Error("should not find non-existent plugin")
	}
}

func TestPluginExistsAtAnyScope(t *testing.T) {
	registry := &PluginRegistry{
		Version: 2,
		Plugins: map[string][]PluginMetadata{
			"test-plugin": {
				{Scope: "project", Version: "1.0.0"},
			},
		},
	}

	if !registry.PluginExistsAtAnyScope("test-plugin") {
		t.Error("should exist at some scope")
	}
	if registry.PluginExistsAtAnyScope("missing") {
		t.Error("should not find non-existent plugin")
	}
}

func TestIsPluginMissing(t *testing.T) {
	registry := &PluginRegistry{
		Version: 2,
		Plugins: map[string][]PluginMetadata{
			"installed@acme-marketplace": {
				{Scope: "user", Version: "1.0.0"},
			},
		},
	}

	tests := []struct {
		name string
		want bool
	}{
		{"installed@acme-marketplace", false},
		{"absent@acme-marketplace", true},
		{"absent", true},
		{"shipped-with-claude@builtin", false},
		{"builtin@acme-marketplace", true},
		{"absent@builtin-marketplace", true},
	}
	for _, tt := range tests {
		if got := registry.IsPluginMissing(tt.name); got != tt.want {
			t.Errorf("IsPluginMissing(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestRemovePluginAtScope(t *testing.T) {
	registry := &PluginRegistry{
		Version: 2,
		Plugins: map[string][]PluginMetadata{
			"multi-scope": {
				{Scope: "user", Version: "1.0.0"},
				{Scope: "project", Version: "2.0.0"},
			},
			"single-scope": {
				{Scope: "user", Version: "1.0.0"},
			},
		},
	}

	// Removing one scope preserves the other
	if !registry.RemovePluginAtScope("multi-scope", "user") {
		t.Error("should return true when removing existing scope")
	}
	instances := registry.GetPluginInstances("multi-scope")
	if len(instances) != 1 {
		t.Fatalf("expected 1 instance remaining, got %d", len(instances))
	}
	if instances[0].Scope != "project" {
		t.Errorf("expected project scope to remain, got %s", instances[0].Scope)
	}

	// Removing last instance removes the plugin entirely
	if !registry.RemovePluginAtScope("single-scope", "user") {
		t.Error("should return true when removing last instance")
	}
	if registry.PluginExistsAtAnyScope("single-scope") {
		t.Error("plugin should be fully removed after last instance deleted")
	}

	// Removing non-existent scope returns false
	if registry.RemovePluginAtScope("multi-scope", "local") {
		t.Error("should return false for non-existent scope")
	}

	// Removing non-existent plugin returns false
	if registry.RemovePluginAtScope("missing", "user") {
		t.Error("should return false for non-existent plugin")
	}
}

func TestSetPluginDeduplicatesScopeEntries(t *testing.T) {
	registry := &PluginRegistry{
		Version: 2,
		Plugins: map[string][]PluginMetadata{
			"commit-commands@claude-plugins-official": {
				{Scope: "user", Version: "1.0.0", GitCommitSha: "aaa111", InstallPath: "/old/path1"},
				{Scope: "user", Version: "1.0.0", GitCommitSha: "bbb222", InstallPath: "/old/path2"},
				{Scope: "project", Version: "1.0.0", GitCommitSha: "ccc333", InstallPath: "/project/path"},
			},
		},
	}

	// Update with new metadata at user scope
	registry.SetPlugin("commit-commands@claude-plugins-official", PluginMetadata{
		Scope:        "user",
		Version:      "2.0.0",
		GitCommitSha: "ddd444",
		InstallPath:  "/new/path",
	})

	instances := registry.GetPluginInstances("commit-commands@claude-plugins-official")

	// Should have exactly 2 entries: one user, one project
	if len(instances) != 2 {
		t.Fatalf("expected 2 instances after dedup, got %d: %+v", len(instances), instances)
	}

	// The surviving user entry should have the updated metadata
	userPlugin, exists := registry.GetPluginAtScope("commit-commands@claude-plugins-official", "user")
	if !exists {
		t.Fatal("user-scope entry should exist")
	}
	if userPlugin.GitCommitSha != "ddd444" {
		t.Errorf("expected SHA ddd444, got %s", userPlugin.GitCommitSha)
	}
	if userPlugin.Version != "2.0.0" {
		t.Errorf("expected version 2.0.0, got %s", userPlugin.Version)
	}
	if userPlugin.InstallPath != "/new/path" {
		t.Errorf("expected path /new/path, got %s", userPlugin.InstallPath)
	}

	// Project-scope entry should be untouched
	projectPlugin, exists := registry.GetPluginAtScope("commit-commands@claude-plugins-official", "project")
	if !exists {
		t.Fatal("project-scope entry should still exist")
	}
	if projectPlugin.GitCommitSha != "ccc333" {
		t.Errorf("expected project SHA ccc333, got %s", projectPlugin.GitCommitSha)
	}
}

func TestGetPluginsForContext(t *testing.T) {
	registry := &PluginRegistry{
		Version: 2,
		Plugins: map[string][]PluginMetadata{
			"global-tool": {
				{Scope: "user", Version: "1.0.0"},
			},
			"project-tool": {
				{Scope: "project", Version: "2.0.0", ProjectPath: "/projects/alpha"},
			},
			"local-tool": {
				{Scope: "local", Version: "3.0.0", ProjectPath: "/projects/alpha"},
			},
			"other-project-tool": {
				{Scope: "project", Version: "4.0.0", ProjectPath: "/projects/beta"},
			},
			"multi-scope-tool": {
				{Scope: "user", Version: "5.0.0"},
				{Scope: "project", Version: "5.1.0", ProjectPath: "/projects/alpha"},
				{Scope: "local", Version: "5.2.0", ProjectPath: "/projects/beta"},
			},
		},
	}

	// With projectDir set, only user plugins + matching project/local plugins
	result := registry.GetPluginsForContext(ValidScopes, "/projects/alpha")
	names := make(map[string]bool)
	for _, sp := range result {
		names[sp.Name+":"+sp.Scope] = true
	}
	if len(result) != 5 {
		t.Errorf("expected 5 results for /projects/alpha context, got %d: %v", len(result), names)
	}
	if !names["global-tool:user"] {
		t.Error("should include user-scope global-tool")
	}
	if !names["project-tool:project"] {
		t.Error("should include project-scope project-tool matching alpha")
	}
	if !names["local-tool:local"] {
		t.Error("should include local-scope local-tool matching alpha")
	}
	if !names["multi-scope-tool:user"] {
		t.Error("should include user-scope multi-scope-tool")
	}
	if !names["multi-scope-tool:project"] {
		t.Error("should include project-scope multi-scope-tool matching alpha")
	}
	if names["other-project-tool:project"] {
		t.Error("should NOT include project-scope other-project-tool (beta)")
	}
	if names["multi-scope-tool:local"] {
		t.Error("should NOT include local-scope multi-scope-tool (beta)")
	}

	// With empty projectDir, returns all plugins (same as GetPluginsAtScopes)
	allResult := registry.GetPluginsForContext(ValidScopes, "")
	if len(allResult) != 7 {
		t.Errorf("expected 7 results for empty projectDir, got %d", len(allResult))
	}

	// User-only scope with projectDir still returns only user plugins
	userOnly := registry.GetPluginsForContext([]string{"user"}, "/projects/alpha")
	if len(userOnly) != 2 {
		t.Errorf("expected 2 user-scope results, got %d", len(userOnly))
	}
}
