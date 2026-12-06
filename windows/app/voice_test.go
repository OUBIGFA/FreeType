package main

import (
	"context"
	"errors"
	"os"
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
