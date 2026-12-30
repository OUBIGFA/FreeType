package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestVoiceImportPreservesWorkingModelOnIncompleteReplacement(t *testing.T) {
	root, source := t.TempDir(), t.TempDir()
	asset := voiceAsset{ID: "example", SHA256: "identity", Files: []string{"model.onnx", "tokens.txt"}}
	for _, name := range asset.Files {
		if err := os.WriteFile(filepath.Join(source, name), []byte("valid model input"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := installVoiceAsset(context.Background(), root, asset, source, nil); err != nil {
		t.Fatal(err)
	}
	if !voiceAssetReady(root, asset) {
		t.Fatal("complete import not available")
	}
	if err := os.Remove(filepath.Join(source, "tokens.txt")); err != nil {
		t.Fatal(err)
	}
	if err := installVoiceAsset(context.Background(), root, asset, source, nil); err == nil {
		t.Fatal("incomplete replacement accepted")
	}
	got, err := os.ReadFile(filepath.Join(root, "example", "tokens.txt"))
	if err != nil || string(got) != "valid model input" {
		t.Fatal("working model was lost", err)
	}
}

func TestVoiceImportRejectsIncorrectRuntimeHash(t *testing.T) {
	root, source := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "runtime.dll"), []byte("wrong"), 0600); err != nil {
		t.Fatal(err)
	}
	asset := voiceAsset{ID: "runtime", SHA256: "identity", Files: []string{"runtime.dll"}, Hashes: []string{"invalid"}}
	if err := installVoiceAsset(context.Background(), root, asset, source, nil); err == nil {
		t.Fatal("unverified native library accepted")
	}
	if voiceAssetReady(root, asset) {
		t.Fatal("failed import became active")
	}
}

func TestVoiceCancelledImportDoesNotBecomeActive(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	root, source := t.TempDir(), t.TempDir()
	asset := voiceAsset{ID: "example", SHA256: "identity", Files: []string{"model.onnx"}}
	if err := os.WriteFile(filepath.Join(source, "model.onnx"), []byte("bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := installVoiceAsset(ctx, root, asset, source, nil); err == nil {
		t.Fatal("cancel ignored")
	}
	if voiceAssetReady(root, asset) {
		t.Fatal("cancelled import active")
	}
}

func TestVoiceReplacementIsCheckedBeforeItBecomesVisible(t *testing.T) {
	root, source := t.TempDir(), t.TempDir()
	asset := voiceAsset{ID: "example", SHA256: "identity", Files: []string{"model.onnx"}}
	write := func(value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(source, "model.onnx"), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("old")
	if err := installVoiceAsset(context.Background(), root, asset, source, nil); err != nil {
		t.Fatal(err)
	}
	write("new")
	err := installVoiceAsset(context.Background(), root, asset, source, func(staged string) error {
		old, _ := os.ReadFile(filepath.Join(root, "example", "model.onnx"))
		candidate, _ := os.ReadFile(filepath.Join(staged, "example", "model.onnx"))
		if string(old) != "old" || string(candidate) != "new" {
			t.Fatal("replacement was published before validation")
		}
		return errors.New("decoder rejected model")
	})
	if err == nil {
		t.Fatal("invalid replacement accepted")
	}
	old, _ := os.ReadFile(filepath.Join(root, "example", "model.onnx"))
	if string(old) != "old" {
		t.Fatal("original model lost")
	}
}

func makeVoiceTarBz2(t *testing.T, rootName string, files map[string]string) (string, string, int64) {
	t.Helper()
	staging := t.TempDir()
	for rel, content := range files {
		full := filepath.Join(staging, rootName, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	archive := filepath.Join(t.TempDir(), rootName+".tar.bz2")
	// 固定用系统自带的 bsdtar：PATH 里可能先找到 Git 的 GNU tar，它把盘符当成远程主机。
	cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "tar.exe"), "-cjf", archive, "-C", staging, rootName)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("tar.exe failed: %v: %s", err, out)
	}
	digest, err := voiceDigest(archive)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(archive)
	if err != nil {
		t.Fatal(err)
	}
	return archive, digest, info.Size()
}

func TestVoiceUpgradeWritesReleaseMetadataAndResolvesTransducerEpochNames(t *testing.T) {
	root := t.TempDir()
	offline, ok := voiceModel("x-asr-zh-en-offline")
	if !ok {
		t.Fatal("missing offline model")
	}
	newRoot := "sherpa-onnx-x-asr-zipformer-transducer-zh-en-punct-int8-2026-09-01"
	archive, digest, size := makeVoiceTarBz2(t, newRoot, map[string]string{
		"encoder-epoch-120-avg-1.int8.onnx": "enc-v2",
		"decoder-epoch-120-avg-1.onnx":      "dec-v2",
		"joiner-epoch-120-avg-1.int8.onnx":  "joi-v2",
		"tokens.txt":                        "tok-v2",
		"README.md":                         "ignored",
	})
	upgraded := voiceAssetWithRelease(offline, voiceRelease{
		Version: "2026-09-01",
		Name:    newRoot + ".tar.bz2",
		URL:     voiceDownloadPrefix + newRoot + ".tar.bz2",
		Bytes:   size,
		SHA256:  digest,
		Root:    newRoot,
	})
	checked := false
	err := installVoiceAsset(context.Background(), root, upgraded, archive, func(staged string) error {
		checked = true
		rel, ready := voiceInstalledRelease(staged, offline)
		if !ready || rel.Version != "2026-09-01" || rel.SHA256 != digest {
			t.Fatalf("staged release mismatch: ready=%v rel=%+v", ready, rel)
		}
		if len(rel.Files) != 4 || rel.Files[0] != "encoder-epoch-120-avg-1.int8.onnx" {
			t.Fatalf("resolved transducer files unexpected: %v", rel.Files)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !checked {
		t.Fatal("check callback did not run")
	}
	installed, ready := voiceInstalledRelease(root, offline)
	if !ready || installed.Version != "2026-09-01" || installed.SHA256 != digest {
		t.Fatalf("installed release mismatch: ready=%v rel=%+v", ready, installed)
	}
	if _, err := os.Stat(filepath.Join(root, offline.ID, "README.md")); !os.IsNotExist(err) {
		t.Fatalf("unrelated archive file should not be extracted: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(root, offline.ID, "release.json"))
	if err != nil {
		t.Fatal(err)
	}
	var meta voiceRelease
	if err := json.Unmarshal(raw, &meta); err != nil || meta.Version != "2026-09-01" {
		t.Fatalf("invalid release.json: %v %+v", err, meta)
	}
}

func TestVoiceRuntimeIgnoresReleaseMetadataOverride(t *testing.T) {
	root := t.TempDir()
	rt := voiceCatalog.Runtime
	dir := filepath.Join(root, rt.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range rt.Files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("dll"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	fakeSHA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := os.WriteFile(filepath.Join(dir, ".installed"), []byte(fakeSHA+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "release.json"), []byte(`{"sha256":"`+fakeSHA+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if voiceAssetReady(root, rt) {
		t.Fatal("runtime must not accept release.json override")
	}
}
