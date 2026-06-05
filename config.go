package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// localConfigFileName is the highest-precedence config location because it
	// travels with the current working directory and is the most explicit
	// per-project override.
	localConfigFileName = "gisty.yaml"

	// xdgConfigRelativePath is the next fallback because it matches the common
	// per-user config layout on Unix-like systems without crowding the home root.
	xdgConfigRelativePath = ".config/gisty/gisty.yaml"

	// legacyHomeConfigFileName is the lowest-precedence home-level fallback so a
	// single-user override still works when no project-local config exists.
	legacyHomeConfigFileName = ".gisty.yaml"
)

// currentWorkingDirectory and currentUserHomeDirectory are indirections so the
// config search order can be tested without mutating the real process working
// directory or the real HOME directory on disk.
var currentWorkingDirectory = os.Getwd
var currentUserHomeDirectory = os.UserHomeDir

// runtimeConfig contains the already-resolved values the CLI needs after config
// loading finishes, so command construction does not need to know anything
// about YAML parsing or config file search paths.
type runtimeConfig struct {
	baseURL      string
	helpPNGBytes []byte
}

// fileConfig mirrors the YAML file shape. The loader normalizes these raw
// values into runtimeConfig after applying precedence and path resolution.
type fileConfig struct {
	URL      string `yaml:"url"`
	HappyPNG string `yaml:"happy_png"`
	PNGFile  string `yaml:"png_file"`
}

// configuredPNGPath returns the configured PNG override field after trimming
// whitespace and enforcing that only one spelling is used at a time.
func (cfg fileConfig) configuredPNGPath() (string, error) {
	happyPNG := strings.TrimSpace(cfg.HappyPNG)
	pngFile := strings.TrimSpace(cfg.PNGFile)

	switch {
	case happyPNG == "" && pngFile == "":
		return "", nil
	case happyPNG != "" && pngFile == "":
		return happyPNG, nil
	case happyPNG == "" && pngFile != "":
		return pngFile, nil
	case happyPNG == pngFile:
		return happyPNG, nil
	default:
		return "", errors.New(`config keys "happy_png" and "png_file" must match when both are set`)
	}
}

// loadRuntimeConfig resolves the highest-precedence config file if one exists,
// then applies its supported overrides on top of the compiled-in defaults.
func loadRuntimeConfig() (*runtimeConfig, error) {
	cfg := &runtimeConfig{
		baseURL:      defaultBaseURL,
		helpPNGBytes: happyPNGBytes,
	}

	configPath, err := resolveConfigPath()
	if err != nil {
		return nil, err
	}
	if configPath == "" {
		return cfg, nil
	}

	fileCfg, err := readFileConfig(configPath)
	if err != nil {
		return nil, err
	}

	if configuredURL := strings.TrimSpace(fileCfg.URL); configuredURL != "" {
		cfg.baseURL = configuredURL
	}

	configuredPNGPath, err := fileCfg.configuredPNGPath()
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", configPath, err)
	}
	if configuredPNGPath == "" {
		return cfg, nil
	}

	resolvedPNGPath := configuredPNGPath
	if !filepath.IsAbs(resolvedPNGPath) {
		resolvedPNGPath = filepath.Join(filepath.Dir(configPath), resolvedPNGPath)
	}

	pngBytes, err := os.ReadFile(resolvedPNGPath)
	if err != nil {
		return nil, fmt.Errorf("read configured PNG %s: %w", resolvedPNGPath, err)
	}

	cfg.helpPNGBytes = pngBytes
	return cfg, nil
}

// resolveConfigPath checks the supported config locations in strict precedence
// order and returns the first existing file path.
func resolveConfigPath() (string, error) {
	cwd, err := currentWorkingDirectory()
	if err != nil {
		return "", fmt.Errorf("resolve current working directory: %w", err)
	}

	localConfigPath := filepath.Join(cwd, localConfigFileName)
	if foundPath, err := firstExistingConfigPath(localConfigPath); err != nil {
		return "", err
	} else if foundPath != "" {
		return foundPath, nil
	}

	homeDir, err := currentUserHomeDirectory()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}

	return firstExistingConfigPath(
		filepath.Join(homeDir, xdgConfigRelativePath),
		filepath.Join(homeDir, legacyHomeConfigFileName),
	)
}

// firstExistingConfigPath walks candidate config paths in order and returns the
// first regular file it finds, skipping missing files and directories.
func firstExistingConfigPath(candidates ...string) (string, error) {
	for _, candidate := range candidates {
		info, err := os.Stat(candidate)
		if err == nil && !info.IsDir() {
			return candidate, nil
		}
		if err == nil && info.IsDir() {
			continue
		}
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		return "", fmt.Errorf("stat config %s: %w", candidate, err)
	}

	return "", nil
}

// readFileConfig parses YAML from disk and reports which config file failed so
// startup errors stay obvious when users maintain multiple possible locations.
func readFileConfig(path string) (*fileConfig, error) {
	configBytes, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}

	var cfg fileConfig
	if err := yaml.Unmarshal(configBytes, &cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}

	return &cfg, nil
}
