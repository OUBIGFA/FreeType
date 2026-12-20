package main

// W01: 大文件断点续传与磁盘空间预检。
// 仅在服务器返回强 ETag（非弱标签 W/）且 206 Partial Content 的 Content-Range
// 精确匹配 bytes <offset>-<total-1>/<total> 时续传；版本变更或不支持 Range 时
// 安全回退从头下载；下载前按可用空间预检，完成后按 SHA-256 校验再原子替换。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type resumeMeta struct {
	URL    string `json:"url"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
	ETag   string `json:"etag"`
}

const minDiskHeadroomBytes int64 = 64 << 20 // 64 MiB 安全余量

func isStrongETag(etag string) bool {
	etag = strings.TrimSpace(etag)
	if len(etag) < 3 {
		return false
	}
	if strings.HasPrefix(etag, "W/") || strings.HasPrefix(etag, "w/") {
		return false
	}
	return strings.HasPrefix(etag, "\"") && strings.HasSuffix(etag, "\"")
}

// checkFreeDiskSpace 在开始下载大文件前预检目标目录所在卷的剩余空间。
func checkFreeDiskSpace(dir string, requiredBytes int64) error {
	if requiredBytes <= 0 {
		return nil
	}
	ptr, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return nil
	}
	var freeBytesAvailable, totalBytes, totalFreeBytes uint64
	if err := windows.GetDiskFreeSpaceEx(ptr, &freeBytesAvailable, &totalBytes, &totalFreeBytes); err != nil {
		return nil
	}
	need := uint64(requiredBytes) + uint64(minDiskHeadroomBytes)
	if freeBytesAvailable < need {
		return fmt.Errorf("磁盘剩余空间不足（需要约 %.0f MB，当前可用 %.0f MB）",
			float64(need)/(1024*1024), float64(freeBytesAvailable)/(1024*1024))
	}
	return nil
}

// parseExactContentRange 严格校验 `bytes <offset>-<total-1>/<total>`。
func parseExactContentRange(header string, wantOffset, wantTotal int64) bool {
	header = strings.TrimSpace(header)
	rest, ok := strings.CutPrefix(header, "bytes ")
	if !ok {
		return false
	}
	span, totalStr, ok := strings.Cut(rest, "/")
	if !ok {
		return false
	}
	startStr, endStr, ok := strings.Cut(span, "-")
	if !ok {
		return false
	}
	start, err1 := strconv.ParseInt(strings.TrimSpace(startStr), 10, 64)
	end, err2 := strconv.ParseInt(strings.TrimSpace(endStr), 10, 64)
	total, err3 := strconv.ParseInt(strings.TrimSpace(totalStr), 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return false
	}
	return start == wantOffset && end == wantTotal-1 && total == wantTotal
}

func resumeKey(digest, rawURL string) string {
	h := sha256.Sum256([]byte(digest + "\n" + rawURL))
	return hex.EncodeToString(h[:8])
}

func loadResumeMeta(path string) (resumeMeta, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return resumeMeta{}, false
	}
	var m resumeMeta
	if json.Unmarshal(raw, &m) != nil {
		return resumeMeta{}, false
	}
	return m, true
}

func saveResumeMeta(path string, meta resumeMeta) {
	if raw, err := json.Marshal(meta); err == nil {
		_ = os.WriteFile(path, raw, 0600)
	}
}

func verifyFileSHA256(path, expected string, expectedSize int64) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() != expectedSize {
		return fmt.Errorf("模型大小不正确：收到 %d 字节", info.Size())
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != expected {
		return fmt.Errorf("模型校验失败，请重新下载")
	}
	return nil
}

// downloadResumable 下载文件到 target，并在中断或取消时保留有效的 .part 断点以便下次续传。
// 校验通过后才原子重命名为 target 并清理断点记录。
func downloadResumable(ctx context.Context, client *http.Client, rawURL, target, digest string, size int64, report modelReporter) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// A verified existing file needs no replacement and may be in use.
	if _, err := os.Stat(target); err == nil {
		return fmt.Errorf("模型已存在，请先删除后重新下载")
	}

	key := resumeKey(digest, rawURL)
	partPath := filepath.Join(dir, "resume-"+key+".part")
	metaPath := partPath + ".meta.json"

	var offset int64
	var savedETag string
	if info, err := os.Stat(partPath); err == nil && info.Mode().IsRegular() {
		if meta, ok := loadResumeMeta(metaPath); ok &&
			meta.URL == rawURL &&
			meta.Digest == digest &&
			meta.Size == size &&
			isStrongETag(meta.ETag) &&
			info.Size() > 0 && info.Size() <= size {
			offset = info.Size()
			savedETag = meta.ETag
		} else {
			_ = os.Remove(partPath)
			_ = os.Remove(metaPath)
		}
	}

	// 若断点恰好已收满，直接校验并原子替换。
	if offset == size && size > 0 {
		report.stage("正在校验模型")
		if err := verifyFileSHA256(partPath, digest, size); err == nil {
			_ = os.Remove(metaPath)
			return os.Rename(partPath, target)
		}
		_ = os.Remove(partPath)
		_ = os.Remove(metaPath)
		offset = 0
		savedETag = ""
	}

	if err := checkFreeDiskSpace(dir, size-offset); err != nil {
		return err
	}

	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return err
		}
		resuming := offset > 0 && savedETag != ""
		if resuming {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
			req.Header.Set("If-Range", savedETag)
		}

		transfer := modelTransfer{
			modelProgress: modelProgress{received: offset, total: size},
			report:        report,
			last:          time.Now().Add(-time.Second),
		}
		if report != nil {
			report(transfer.modelProgress)
		}

		response, err := client.Do(req)
		if err != nil {
			return err
		}

		// 416 Range Not Satisfiable：清理旧断点并安全从头重试一次。
		if resuming && response.StatusCode == http.StatusRequestedRangeNotSatisfiable {
			response.Body.Close()
			_ = os.Remove(partPath)
			_ = os.Remove(metaPath)
			offset = 0
			savedETag = ""
			continue
		}

		var file *os.File
		var remain int64
		switch response.StatusCode {
		case http.StatusPartialContent:
			respETag := strings.TrimSpace(response.Header.Get("ETag"))
			if !resuming ||
				!parseExactContentRange(response.Header.Get("Content-Range"), offset, size) ||
				(respETag != "" && respETag != savedETag) {
				response.Body.Close()
				_ = os.Remove(partPath)
				_ = os.Remove(metaPath)
				offset = 0
				savedETag = ""
				continue
			}
			file, err = os.OpenFile(partPath, os.O_WRONLY|os.O_APPEND, 0600)
			if err != nil {
				response.Body.Close()
				return err
			}
			remain = size - offset
		case http.StatusOK:
			offset = 0
			transfer.received = 0
			file, err = os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
			if err != nil {
				response.Body.Close()
				return err
			}
			respETag := strings.TrimSpace(response.Header.Get("ETag"))
			if isStrongETag(respETag) {
				saveResumeMeta(metaPath, resumeMeta{URL: rawURL, Digest: digest, Size: size, ETag: respETag})
			} else {
				_ = os.Remove(metaPath)
			}
			remain = size
		default:
			status := response.Status
			response.Body.Close()
			return fmt.Errorf("下载失败：%s", status)
		}

		var out io.Writer = file
		if report != nil {
			out = io.MultiWriter(file, &transfer)
		}
		written, copyErr := io.Copy(out, io.LimitReader(response.Body, remain+1))
		response.Body.Close()
		syncErr := file.Sync()
		closeErr := file.Close()

		if copyErr != nil {
			// 中断/取消时保留有效断点，不删 .part（除非没有强 ETag）。
			if _, ok := loadResumeMeta(metaPath); !ok {
				_ = os.Remove(partPath)
			}
			return copyErr
		}
		if syncErr != nil {
			return syncErr
		}
		if closeErr != nil {
			return closeErr
		}
		if offset+written != size {
			if _, ok := loadResumeMeta(metaPath); !ok {
				_ = os.Remove(partPath)
			}
			return fmt.Errorf("模型大小不正确：收到 %d 字节", offset+written)
		}
		report.stage("正在校验模型")
		if err := verifyFileSHA256(partPath, digest, size); err != nil {
			_ = os.Remove(partPath)
			_ = os.Remove(metaPath)
			return err
		}
		_ = os.Remove(metaPath)
		if _, err := os.Stat(target); err == nil {
			_ = os.Remove(partPath)
			return fmt.Errorf("模型已存在，请先删除后重新下载")
		}
		return os.Rename(partPath, target)
	}
	return errors.New("下载重试后仍无法续传，请稍后重试")
}

// unused keepalive guard for unsafe import check on windows.GetDiskFreeSpaceEx
var _ = unsafe.Sizeof(uint64(0))
