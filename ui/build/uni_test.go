// Copyright (C) 2026 The HachimiAOSP Project
// SPDX-License-Identifier: Apache-2.0

package build

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestUniStateRoundTripAndPhonyScan(t *testing.T) {
	dir := t.TempDir()
	ninjaFile := filepath.Join(dir, "build.ninja")
	ninjaBody := "" +
		"rule cc\n  command = clang\n" +
		"build out/obj/foo.o: cc foo.cc\n" +
		"build SystemUI: phony out/SystemUI.apk\n" +
		"build Settings: phony out/Settings.apk\n" +
		"build out/target/product/foo.apk: phony out/foo.apk\n" +
		"build SystemUI: phony out/SystemUI.apk\n"
	if err := os.WriteFile(ninjaFile, []byte(ninjaBody), 0644); err != nil {
		t.Fatal(err)
	}

	mods := collectNinjaPhonyModules(ninjaFile)
	wantMods := []string{"Settings", "SystemUI"}
	if !reflect.DeepEqual(mods, wantMods) {
		t.Fatalf("collectNinjaPhonyModules() = %v, want %v", mods, wantMods)
	}

	files, fp, err := collectUniGraphFiles([]string{ninjaFile, filepath.Join(dir, "missing.ninja")})
	if err != nil {
		t.Fatalf("collectUniGraphFiles() error = %v", err)
	}
	if len(files) != 1 || fp == "" {
		t.Fatalf("unexpected graph files=%+v fp=%q", files, fp)
	}

	statePath := filepath.Join(dir, "uni_state.json")
	in := uniState{
		Version:          uniStateVersion,
		SourceRoot:       dir,
		OutDir:           filepath.Join(dir, "out"),
		TargetProduct:    "hachimi_sheng",
		TargetDevice:     "sheng",
		TargetRelease:    "cp4a",
		BuildVariant:     "userdebug",
		BuildDateTime:    "1700000000",
		CombinedNinja:    ninjaFile,
		ProductPackages:  []string{"SystemUI", "Settings"},
		AllModules:       mods,
		GraphFingerprint: fp,
		GraphFiles:       files,
	}
	if err := saveUniState(statePath, in); err != nil {
		t.Fatalf("saveUniState() error = %v", err)
	}
	out, err := loadUniState(statePath)
	if err != nil {
		t.Fatalf("loadUniState() error = %v", err)
	}
	if !reflect.DeepEqual(out, in) {
		t.Fatalf("round-trip mismatch:\ngot  %+v\nwant %+v", out, in)
	}
}
