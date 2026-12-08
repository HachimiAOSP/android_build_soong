// Copyright (C) 2026 The HachimiAOSP Project
// SPDX-License-Identifier: Apache-2.0

package build

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const uniStateVersion = 7

type uniGraphFile struct {
	Path        string `json:"path"`
	Size        int64  `json:"size"`
	ModTimeNano int64  `json:"mod_time_nano"`
}

type uniState struct {
	Version           int            `json:"version"`
	SourceRoot        string         `json:"source_root"`
	OutDir            string         `json:"out_dir"`
	ProductOut        string         `json:"product_out"`
	TargetProduct     string         `json:"target_product"`
	TargetDevice      string         `json:"target_device"`
	TargetRelease     string         `json:"target_release"`
	BuildVariant      string         `json:"build_variant"`
	BuildDateTime     string         `json:"build_date_time"`
	BuildDateTimeFile string         `json:"build_date_time_file"`
	KatiSuffix        string         `json:"kati_suffix"`
	SkipKatiNinja     bool           `json:"skip_kati_ninja"`
	CombinedNinja     string         `json:"combined_ninja"`
	SoongNinja        string         `json:"soong_ninja"`
	SoongVariables    string         `json:"soong_variables"`
	KatiEnvironment   string         `json:"kati_environment"`
	KatiBuildNinja    string         `json:"kati_build_ninja"`
	KatiPackageNinja  string         `json:"kati_package_ninja"`
	OriginalArgs      []string       `json:"original_args"`
	NinjaArgs         []string       `json:"ninja_args"`
	ProductPackages   []string       `json:"product_packages"`
	AllModules        []string       `json:"all_modules"`
	R8Modules         []string       `json:"r8_modules"`
	R8ModulesReady    bool           `json:"r8_modules_ready"`
	TaskMetadata      string         `json:"task_metadata,omitempty"`
	Dist              bool           `json:"dist"`
	GraphFingerprint     string            `json:"graph_fingerprint"`
	GraphFiles           []uniGraphFile    `json:"graph_files"`
	ReleaseConfigVars    map[string]string `json:"release_config_vars,omitempty"`
	AndroidJavaHome      string            `json:"android_java_home,omitempty"`
	BrokenDupRules       bool              `json:"broken_dup_rules,omitempty"`
	BrokenMissingOutputs bool              `json:"broken_missing_outputs,omitempty"`
	BrokenNinjaEnvVars   []string          `json:"broken_ninja_env_vars,omitempty"`
}

func saveUniState(path string, state uniState) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0777); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".uni-state-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0666); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

func loadUniState(path string) (uniState, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return uniState{}, err
	}
	var state uniState
	if err := json.Unmarshal(data, &state); err != nil {
		return uniState{}, err
	}
	return state, nil
}

func collectUniGraphFiles(paths []string) ([]uniGraphFile, string, error) {
	seen := make(map[string]struct{}, len(paths))
	files := make([]uniGraphFile, 0, len(paths))
	hash := sha256.New()
	for _, raw := range paths {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		clean := filepath.Clean(raw)
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		info, err := os.Stat(clean)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, "", err
		}
		entry := uniGraphFile{
			Path:        clean,
			Size:        info.Size(),
			ModTimeNano: info.ModTime().UnixNano(),
		}
		files = append(files, entry)
		fmt.Fprintf(hash, "%s\x00%d\x00%d\n", entry.Path, entry.Size, entry.ModTimeNano)
	}
	return files, hex.EncodeToString(hash.Sum(nil)), nil
}

func collectNinjaPhonyModules(ninjaPaths ...string) []string {
	seen := make(map[string]struct{})
	for _, path := range ninjaPaths {
		if strings.TrimSpace(path) == "" {
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			if !strings.HasPrefix(line, "build ") {
				continue
			}
			colon := strings.IndexByte(line, ':')
			if colon <= len("build ") {
				continue
			}
			rest := strings.TrimSpace(line[colon+1:])
			if !strings.HasPrefix(rest, "phony") {
				continue
			}
			if len(rest) > len("phony") && rest[len("phony")] != ' ' && rest[len("phony")] != '\t' {
				continue
			}
			target := strings.TrimSpace(line[len("build "):colon])
			if target == "" || strings.ContainsAny(target, " \t/|") {
				continue
			}
			seen[target] = struct{}{}
		}
		f.Close()
	}
	modules := make([]string, 0, len(seen))
	for name := range seen {
		modules = append(modules, name)
	}
	sort.Strings(modules)
	return modules
}

func absIfSet(ctx Context, path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	return absPath(ctx, path)
}

// BuildUniPrepare runs product config, Soong, and Kati to prepare the build
// graph without executing Ninja, then writes the v7 uni state JSON file.
func BuildUniPrepare(ctx Context, config Config) {
	statePath, ok := config.Environment().Get("UNI_STATE_FILE")
	if !ok || strings.TrimSpace(statePath) == "" {
		ctx.Fatalln("UNI_STATE_FILE must be set for --uni-prepare-mode")
	}

	wasDist := config.Dist()
	origArgs := append([]string(nil), config.Arguments()...)
	config.SetSkipNinja(true)
	config.dist = false

	Build(ctx, config)

	buildDateTimeFile, _ := config.Environment().Get("BUILD_DATETIME_FILE")
	targetRelease, _ := config.Environment().Get("TARGET_RELEASE")
	targetProduct, _ := config.TargetProductOrErr()

	combinedNinja := absIfSet(ctx, config.CombinedNinjaFile())
	soongNinja := absIfSet(ctx, config.SoongNinjaFile())
	soongVars := absIfSet(ctx, config.SoongVarsFile())
	buildDateAbs := absIfSet(ctx, buildDateTimeFile)

	var katiEnv, katiBuild, katiPkg string
	graphPaths := []string{combinedNinja, soongNinja, soongVars, buildDateAbs}
	if !config.SkipKatiNinja() && config.HasKatiSuffix() {
		katiEnv = absIfSet(ctx, config.KatiEnvFile())
		katiBuild = absIfSet(ctx, config.KatiBuildNinjaFile())
		katiPkg = absIfSet(ctx, config.KatiPackageNinjaFile())
		graphPaths = append(graphPaths, katiEnv, katiBuild, katiPkg)
	}

	graphFiles, fingerprint, err := collectUniGraphFiles(graphPaths)
	if err != nil {
		ctx.Fatalln("Failed to fingerprint prepared graph:", err)
	}

	ninjaArgs := append([]string(nil), config.NinjaArgs()...)
	if len(ninjaArgs) == 0 {
		ninjaArgs = append([]string(nil), origArgs...)
	}

	allModules := collectNinjaPhonyModules(soongNinja, katiBuild)
	var releaseVars map[string]string
	if len(config.releaseConfigVars) > 0 {
		releaseVars = make(map[string]string, len(config.releaseConfigVars))
		for k, v := range config.releaseConfigVars {
			releaseVars[k] = v
		}
	}
	androidJavaHome, _ := config.Environment().Get("ANDROID_JAVA_HOME")

	state := uniState{
		Version:              uniStateVersion,
		SourceRoot:           absPath(ctx, "."),
		OutDir:               absPath(ctx, config.OutDir()),
		ProductOut:           absIfSet(ctx, config.ProductOut()),
		TargetProduct:        targetProduct,
		TargetDevice:         config.TargetDevice(),
		TargetRelease:        targetRelease,
		BuildVariant:         config.TargetBuildVariant(),
		BuildDateTime:        config.BuildDateTime(),
		BuildDateTimeFile:    buildDateAbs,
		KatiSuffix:           config.KatiSuffix(),
		SkipKatiNinja:        config.SkipKatiNinja(),
		CombinedNinja:        combinedNinja,
		SoongNinja:           soongNinja,
		SoongVariables:       soongVars,
		KatiEnvironment:      katiEnv,
		KatiBuildNinja:       katiBuild,
		KatiPackageNinja:     katiPkg,
		OriginalArgs:         origArgs,
		NinjaArgs:            ninjaArgs,
		ProductPackages:      append([]string(nil), config.uniProductPackages...),
		AllModules:           allModules,
		Dist:                 wasDist,
		GraphFingerprint:     fingerprint,
		GraphFiles:           graphFiles,
		ReleaseConfigVars:    releaseVars,
		AndroidJavaHome:      androidJavaHome,
		BrokenDupRules:       config.BuildBrokenDupRules(),
		BrokenMissingOutputs: config.BuildBrokenMissingOutputs(),
		BrokenNinjaEnvVars:   append([]string(nil), config.BuildBrokenNinjaUsesEnvVars()...),
	}

	if err := saveUniState(statePath, state); err != nil {
		ctx.Fatalln("Failed to write UNI_STATE_FILE:", err)
	}
}

func readSoongEnvEntry(soongOutDir, key string) string {
	data, err := os.ReadFile(filepath.Join(soongOutDir, "soong.environment.available"))
	if err != nil {
		return ""
	}
	var env struct {
		Entries map[string]string `json:"entries"`
	}
	if err := json.Unmarshal(data, &env); err != nil {
		return ""
	}
	return strings.TrimSpace(env.Entries[key])
}

// BuildUniNinja executes Ninja against a graph previously prepared by
// BuildUniPrepare, restoring build identity from UNI_STATE_FILE without
// re-running product config, Soong, or Kati.
func BuildUniNinja(ctx Context, config Config) {
	var javaHomeFallback string
	if statePath, ok := config.Environment().Get("UNI_STATE_FILE"); ok && strings.TrimSpace(statePath) != "" {
		state, err := loadUniState(statePath)
		if err != nil {
			ctx.Fatalf("Failed to load UNI_STATE_FILE %q: %v", statePath, err)
		}
		if state.Version != uniStateVersion {
			ctx.Fatalf("Unsupported UNI_STATE_FILE version %d (want %d)", state.Version, uniStateVersion)
		}
		if state.TargetProduct != "" {
			if _, exists := config.Environment().Get("TARGET_PRODUCT"); !exists {
				config.Environment().Set("TARGET_PRODUCT", state.TargetProduct)
			}
		}
		if state.TargetDevice != "" {
			config.SetTargetDevice(state.TargetDevice)
		}
		if state.BuildDateTime != "" {
			config.buildDateTime = state.BuildDateTime
		}
		if state.BuildDateTimeFile != "" {
			config.Environment().Set("BUILD_DATETIME_FILE", state.BuildDateTimeFile)
		}
		if state.KatiSuffix != "" {
			config.SetKatiSuffix(state.KatiSuffix)
		}
		config.skipKatiNinja = state.SkipKatiNinja
		config.skipKatiControlledByFlags = true
		if len(state.ReleaseConfigVars) > 0 {
			config.releaseConfigVars = make(map[string]string, len(state.ReleaseConfigVars))
			for k, v := range state.ReleaseConfigVars {
				config.releaseConfigVars[k] = v
			}
		}
		javaHomeFallback = strings.TrimSpace(state.AndroidJavaHome)
		if state.BrokenDupRules {
			config.SetBuildBrokenDupRules(true)
		}
		if state.BrokenMissingOutputs {
			config.SetBuildBrokenMissingOutputs(true)
		}
		if len(state.BrokenNinjaEnvVars) > 0 {
			config.SetBuildBrokenNinjaUsesEnvVars(state.BrokenNinjaEnvVars)
		}
	}

	if _, hasOverride := config.Environment().Get("OVERRIDE_ANDROID_JAVA_HOME"); !hasOverride && len(config.releaseConfigVars) == 0 {
		if javaHomeFallback == "" {
			javaHomeFallback = readSoongEnvEntry(config.SoongOutDir(), "ANDROID_JAVA_HOME")
		}
		if javaHomeFallback != "" {
			config.Environment().Set("OVERRIDE_ANDROID_JAVA_HOME", javaHomeFallback)
		}
	}

	config.skipConfig = true
	config.skipSoong = true
	config.skipKati = true
	config.SetSkipNinja(false)

	Build(ctx, config)
}
