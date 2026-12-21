package main

// Model preparation belongs to the settings process. The input server only
// reads a completed installation; importing never enables microphone access.
import (
	"archive/tar"
	"compress/bzip2"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type voiceAsset struct {
	ID, Name, URL, SHA256, Root, Title, Kind, Description, License, Homepage, Version, AssetPrefix string
	Bytes                                                                                          int64
	Files, Hashes                                                                                  []string
}

type voiceRelease struct {
	Version string   `json:"version"`
	Name    string   `json:"name"`
	URL     string   `json:"url"`
	Bytes   int64    `json:"bytes"`
	SHA256  string   `json:"sha256"`
	Root    string   `json:"root"`
	Files   []string `json:"files,omitempty"`
}

//go:embed voice_models.json
var voiceCatalogJSON []byte
var voiceCatalog = func() struct {
	Runtime, VAD voiceAsset
	Models       []voiceAsset
} {
	var c struct {
		Runtime, VAD voiceAsset
		Models       []voiceAsset
	}
	if err := json.Unmarshal(voiceCatalogJSON, &c); err != nil {
		panic(err)
	}
	return c
}()

func validVoiceSHA256(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	for i := 0; i < len(value); i++ {
		ch := value[i]
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return false
		}
	}
	return true
}

func safeVoiceRelativeFile(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "\\") || strings.Contains(name, ":") {
		return false
	}
	cleaned := path.Clean(strings.ReplaceAll(name, "\\", "/"))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return false
	}
	return cleaned == strings.ReplaceAll(name, "\\", "/")
}

func voiceAssetWithRelease(a voiceAsset, rel voiceRelease) voiceAsset {
	updated := a
	if rel.Version != "" {
		updated.Version = rel.Version
	}
	if rel.Name != "" {
		updated.Name = rel.Name
	}
	if rel.URL != "" {
		updated.URL = rel.URL
	}
	if rel.Bytes > 0 {
		updated.Bytes = rel.Bytes
	}
	if rel.SHA256 != "" {
		updated.SHA256 = rel.SHA256
	}
	if rel.Root != "" {
		updated.Root = rel.Root
	}
	if len(rel.Files) > 0 {
		updated.Files = append([]string{}, rel.Files...)
	}
	return updated
}

func voiceInstalledRelease(root string, a voiceAsset) (voiceRelease, bool) {
	dir := filepath.Join(root, a.ID)
	markerBytes, err := os.ReadFile(filepath.Join(dir, ".installed"))
	if err != nil {
		return voiceRelease{}, false
	}
	marker := strings.TrimSpace(string(markerBytes))
	release := voiceRelease{
		Version: a.Version,
		Name:    a.Name,
		URL:     a.URL,
		Bytes:   a.Bytes,
		SHA256:  a.SHA256,
		Root:    a.Root,
		Files:   append([]string{}, a.Files...),
	}
	expectedSHA := a.SHA256
	// Runtime DLLs and VAD remain pinned to voice_models.json hashes;
	// recognition models may carry a verified release.json from an upgrade.
	if a.Kind != "" {
		data, readErr := os.ReadFile(filepath.Join(dir, "release.json"))
		if readErr == nil {
			var installed voiceRelease
			if json.Unmarshal(data, &installed) != nil || !validVoiceSHA256(installed.SHA256) {
				return voiceRelease{}, false
			}
			if len(installed.Files) > 0 {
				for _, file := range installed.Files {
					if !safeVoiceRelativeFile(file) {
						return voiceRelease{}, false
					}
				}
				release.Files = installed.Files
			}
			release.Version = installed.Version
			release.Name = installed.Name
			release.URL = installed.URL
			release.Bytes = installed.Bytes
			release.SHA256 = installed.SHA256
			release.Root = installed.Root
			expectedSHA = installed.SHA256
		} else if !errors.Is(readErr, os.ErrNotExist) {
			return voiceRelease{}, false
		}
	}
	if marker != expectedSHA {
		return voiceRelease{}, false
	}
	for _, name := range release.Files {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return voiceRelease{}, false
		}
	}
	return release, true
}

func voiceAssetReady(root string, a voiceAsset) bool {
	_, ok := voiceInstalledRelease(root, a)
	return ok
}

func voiceDigest(file string) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyVoiceFile(ctx context.Context, source, target string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 3<<30 {
		return fmt.Errorf("模型文件无效：%s", filepath.Base(source))
	}
	if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, &voiceContextReader{ctx: ctx, r: in})
	closed := out.Close()
	if err != nil {
		return err
	}
	return closed
}

type voiceContextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r *voiceContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func matchTransducerSlot(rel string) string {
	if strings.Contains(rel, "/") {
		return ""
	}
	lower := strings.ToLower(rel)
	switch {
	case lower == "tokens.txt":
		return "tokens"
	case strings.HasPrefix(lower, "encoder") && strings.HasSuffix(lower, ".int8.onnx"):
		return "encoder"
	case strings.HasPrefix(lower, "decoder") && strings.HasSuffix(lower, ".onnx"):
		return "decoder"
	case strings.HasPrefix(lower, "joiner") && strings.HasSuffix(lower, ".int8.onnx"):
		return "joiner"
	default:
		return ""
	}
}

func extractVoiceArchive(ctx context.Context, a voiceAsset, source, target string) ([]string, error) {
	digest, err := voiceDigest(source)
	if err != nil {
		return nil, err
	}
	if digest != a.SHA256 {
		return nil, fmt.Errorf("压缩包校验失败；请选择对应模型的原始下载文件")
	}
	f, err := os.Open(source)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	reader := tar.NewReader(bzip2.NewReader(&voiceContextReader{ctx: ctx, r: f}))
	// Extract only named inputs. Symlinks and unrelated archive paths never
	// become executable content or escape the private staging directory.
	wanted := map[string]string{}
	for _, name := range a.Files {
		wanted[path.Join(a.Root, name)] = name
	}
	prefix := ""
	if a.Root != "" {
		prefix = strings.TrimSuffix(a.Root, "/") + "/"
	}
	allowTransducerFallback := a.Kind == "online" || a.Kind == "offline"
	extractedExact := map[string]bool{}
	slotCandidates := map[string][]string{}
	extractedExtra := []string{}
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		cleanName := strings.TrimPrefix(header.Name, "./")
		name, exact := wanted[cleanName]
		if !exact {
			if !allowTransducerFallback || !strings.HasPrefix(cleanName, prefix) {
				continue
			}
			rel := strings.TrimPrefix(cleanName, prefix)
			if matchTransducerSlot(rel) == "" || !safeVoiceRelativeFile(rel) {
				continue
			}
			name = rel
		}
		if header.Typeflag != tar.TypeReg || header.Size <= 0 || header.Size > 3<<30 {
			return nil, fmt.Errorf("压缩包中的模型文件无效：%s", name)
		}
		file := filepath.Join(target, filepath.FromSlash(name))
		if err = os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			return nil, err
		}
		out, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return nil, err
		}
		_, err = io.Copy(out, reader)
		closed := out.Close()
		if err != nil {
			return nil, err
		}
		if closed != nil {
			return nil, closed
		}
		if exact {
			extractedExact[name] = true
		} else {
			extractedExtra = append(extractedExtra, name)
		}
		if allowTransducerFallback {
			if matchedSlot := matchTransducerSlot(name); matchedSlot != "" {
				slotCandidates[matchedSlot] = append(slotCandidates[matchedSlot], name)
			}
		}
	}
	allExact := len(a.Files) > 0
	for _, file := range a.Files {
		if !extractedExact[file] {
			allExact = false
			break
		}
	}
	if allExact {
		for _, extra := range extractedExtra {
			_ = os.Remove(filepath.Join(target, filepath.FromSlash(extra)))
		}
		return append([]string{}, a.Files...), nil
	}
	if allowTransducerFallback {
		order := []string{"encoder", "decoder", "joiner", "tokens"}
		resolved := make([]string, 0, len(order))
		ok := true
		for _, slot := range order {
			candidates := slotCandidates[slot]
			if len(candidates) != 1 {
				ok = false
				break
			}
			resolved = append(resolved, candidates[0])
		}
		if ok {
			kept := map[string]bool{}
			for _, file := range resolved {
				kept[file] = true
			}
			for _, extra := range extractedExtra {
				if !kept[extra] {
					_ = os.Remove(filepath.Join(target, filepath.FromSlash(extra)))
				}
			}
			return resolved, nil
		}
	}
	return append([]string{}, a.Files...), nil
}

func installVoiceAsset(ctx context.Context, root string, a voiceAsset, source string, check func(string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	unlock, err := modelLock(root, "voice-"+a.ID)
	if err != nil {
		return err
	}
	defer unlock()
	workspace, err := os.MkdirTemp(root, a.ID+"-import-")
	if err != nil {
		return err
	}
	defer func() {
		if _, e := os.Stat(workspace); e == nil {
			_ = trashFile(workspace)
		}
	}()
	stage := filepath.Join(workspace, a.ID)
	if err = os.Mkdir(stage, 0700); err != nil {
		return err
	}
	info, err := os.Stat(source)
	if err != nil {
		return err
	}
	resolvedFiles := append([]string{}, a.Files...)
	if info.IsDir() {
		base := source
		for _, candidate := range []string{source, filepath.Join(source, filepath.FromSlash(a.Root)), filepath.Join(source, a.ID)} {
			if _, e := os.Stat(filepath.Join(candidate, filepath.FromSlash(a.Files[0]))); e == nil {
				base = candidate
				break
			}
		}
		for _, file := range a.Files {
			if err = copyVoiceFile(ctx, filepath.Join(base, filepath.FromSlash(file)), filepath.Join(stage, filepath.FromSlash(file))); err != nil {
				return err
			}
		}
	} else if strings.HasSuffix(strings.ToLower(source), ".tar.bz2") {
		resolvedFiles, err = extractVoiceArchive(ctx, a, source, stage)
		if err != nil {
			return err
		}
	} else if len(a.Files) == 1 {
		if err = copyVoiceFile(ctx, source, filepath.Join(stage, a.Files[0])); err != nil {
			return err
		}
	} else {
		return fmt.Errorf("请选择模型原始压缩包或包含全部文件的目录")
	}
	for i, file := range resolvedFiles {
		full := filepath.Join(stage, filepath.FromSlash(file))
		info, e := os.Stat(full)
		if e != nil || info.Size() == 0 {
			return fmt.Errorf("模型缺少文件：%s", file)
		}
		expected := ""
		if i < len(a.Hashes) {
			expected = a.Hashes[i]
		} else if a.ID == "vad" {
			expected = a.SHA256
		}
		if expected != "" {
			got, e := voiceDigest(full)
			if e != nil {
				return e
			}
			if got != expected {
				return fmt.Errorf("文件校验失败：%s", file)
			}
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if a.Kind != "" {
		meta := voiceRelease{
			Version: a.Version,
			Name:    a.Name,
			URL:     a.URL,
			Bytes:   a.Bytes,
			SHA256:  a.SHA256,
			Root:    a.Root,
			Files:   resolvedFiles,
		}
		encoded, err := json.Marshal(meta)
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(stage, "release.json"), encoded, 0600); err != nil {
			return err
		}
	}
	if err = os.WriteFile(filepath.Join(stage, ".installed"), []byte(a.SHA256+"\n"), 0600); err != nil {
		return err
	}
	if check != nil {
		// The decoder sees a complete private model root. Same-volume hard links
		// let it reuse read-only dependencies without copying gigabytes or
		// exposing an unverified replacement to an active input session.
		for _, dependency := range append([]voiceAsset{voiceCatalog.Runtime, voiceCatalog.VAD}, voiceCatalog.Models...) {
			if dependency.ID == a.ID {
				continue
			}
			installedDep, ready := voiceInstalledRelease(root, dependency)
			if !ready {
				continue
			}
			filesToLink := append(append([]string{}, installedDep.Files...), ".installed")
			if _, e := os.Stat(filepath.Join(root, dependency.ID, "release.json")); e == nil {
				filesToLink = append(filesToLink, "release.json")
			}
			for _, file := range filesToLink {
				target := filepath.Join(workspace, dependency.ID, filepath.FromSlash(file))
				if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
					return err
				}
				src := filepath.Join(root, dependency.ID, filepath.FromSlash(file))
				if err = linkOrCopyVoiceFile(src, target); err != nil {
					return err
				}
			}
		}
		if err = check(workspace); err != nil {
			return err
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	target := filepath.Join(root, a.ID)
	previous := filepath.Join(workspace, "previous")
	old := false
	if _, e := os.Stat(target); e == nil {
		if err = os.Rename(target, previous); err != nil {
			return err
		}
		old = true
	}
	if err = os.Rename(stage, target); err != nil {
		if old {
			_ = os.Rename(previous, target)
		}
		return err
	}
	if old {
		if err = trashFile(previous); err != nil {
			return fmt.Errorf("模型已导入；旧文件保留：%w", err)
		}
	}
	return nil
}

// linkOrCopyVoiceFile 优先硬链接以节省试加载空间；遇到跨卷、exFAT 或受限 ACL 拒绝时安全回退为复制。
func linkOrCopyVoiceFile(src, dst string) error {
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
