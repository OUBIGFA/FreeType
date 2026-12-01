package main

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// 固定版本引擎的真实能力清单，由准备脚本生成；不能把只读格式列作导出格式。
//
//go:embed dictionary_formats.json
var dictionaryFormatsJSON []byte

type dictionaryFormat struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Extension string `json:"extension"`
}

var dictionaryFormats = func() struct {
	Import []dictionaryFormat `json:"importFormats"`
	Export []dictionaryFormat `json:"exportFormats"`
} {
	var data struct {
		Import []dictionaryFormat `json:"importFormats"`
		Export []dictionaryFormat `json:"exportFormats"`
	}
	if err := json.Unmarshal(dictionaryFormatsJSON, &data); err != nil {
		panic(err)
	}
	return data
}()

func findDictionaryFormat(formats []dictionaryFormat, id string) (dictionaryFormat, bool) {
	for _, f := range formats {
		if f.ID == id {
			return f, true
		}
	}
	return dictionaryFormat{}, false
}

type dictionaryConversionReport struct {
	Imported int `json:"imported"`
	Exported int `json:"exported"`
	Filtered int `json:"filtered"`
	Errors   []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

// 独立低优先级子进程只处理本地文件；不启用联网词频生成，不借用服务的引擎线程。
func runDictionaryConverter(ctx context.Context, resources string, args ...string) (dictionaryConversionReport, error) {
	var result struct {
		Schema int                        `json:"schema"`
		OK     bool                       `json:"ok"`
		Result dictionaryConversionReport `json:"result"`
		Error  struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	dir := filepath.Join(resources, "bin", "dictionary-converter")
	exe := filepath.Join(dir, "ImeWlConverterCmd.exe")
	if _, err := os.Stat(exe); err != nil {
		return result.Result, fmt.Errorf("转换组件不可用，请重新安装 FreeType：%w", err)
	}
	command := exec.CommandContext(ctx, exe, append(args, "--json")...)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000 | 0x00004000}
	command.Env = append(os.Environ(), "DOTNET_ROOT="+filepath.Join(dir, "runtime"), "DOTNET_ROOT_X64="+filepath.Join(dir, "runtime"), "DOTNET_MULTILEVEL_LOOKUP=0", "DOTNET_ROLL_FORWARD=LatestPatch", "DOTNET_CLI_TELEMETRY_OPTOUT=1")
	command.WaitDelay = 5 * time.Second
	var stderr bytes.Buffer
	command.Stderr = &stderr
	raw, err := command.Output()
	if ctx.Err() != nil {
		return result.Result, ctx.Err()
	}
	parseErr := json.Unmarshal(raw, &result)
	if parseErr != nil || result.Schema != 1 {
		return result.Result, fmt.Errorf("转换组件未返回有效结果：%v %s", err, strings.TrimSpace(stderr.String()))
	}
	if len(result.Result.Errors) > 0 {
		return result.Result, fmt.Errorf("转换未完成：%s", result.Result.Errors[0].Message)
	}
	if err != nil || !result.OK {
		return result.Result, fmt.Errorf("转换失败：%s", result.Error.Message)
	}
	return result.Result, nil
}

// 通用词表保留原编码，不让转换器把无效三列或超出其整数范围的权重默默变成零。
func inspectTransferWords(path string, forConverter bool) (int, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 2*1024*1024)
	count := 0
	for scanner.Scan() {
		line := strings.TrimPrefix(scanner.Text(), "\ufeff")
		if strings.TrimSpace(line) == "" {
			continue
		}
		columns := strings.Split(line, "\t")
		if len(columns) != 3 || columns[0] == "" || columns[1] == "" {
			return 0, fmt.Errorf("第 %d 行应为词语、编码、词频三列", count+1)
		}
		weight, err := strconv.ParseUint(columns[2], 10, 32)
		if err != nil {
			return 0, fmt.Errorf("第 %d 行词频应为 0 到 4294967295 的整数", count+1)
		}
		if forConverter && weight > 2147483647 {
			return 0, fmt.Errorf("第 %d 行词频超出转换器范围；请选择通用词表保留原权重", count+1)
		}
		count++
	}
	if err := scanner.Err(); err != nil {
		return 0, err
	}
	if count == 0 {
		return 0, errors.New("词表没有可转换的词条")
	}
	return count, nil
}

var rimeDictionaryName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)

// 完整成功后才替换目标；错误、取消和超时均保留原文件，临时文件也不放入用户词库目录。
func convertDictionaryFile(ctx context.Context, resources, input, inputFormat, outputFormat, output string) (dictionaryConversionReport, error) {
	var report dictionaryConversionReport
	if _, ok := findDictionaryFormat(dictionaryFormats.Import, inputFormat); !ok {
		return report, errors.New("不支持这个来源格式")
	}
	format, ok := findDictionaryFormat(dictionaryFormats.Export, outputFormat)
	if !ok {
		return report, errors.New("不支持这个目标格式")
	}
	source, err := os.Stat(input)
	if err != nil {
		return report, err
	}
	if !source.Mode().IsRegular() {
		return report, errors.New("请选择词库文件")
	}
	if target, err := os.Stat(output); err == nil && os.SameFile(source, target) {
		return report, errors.New("输出文件不能覆盖原词库，请选择其他文件")
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	rimeName := ""
	if outputFormat == "rime" {
		rimeName = strings.TrimSuffix(filepath.Base(output), ".dict.yaml")
		if !strings.HasSuffix(output, ".dict.yaml") || !rimeDictionaryName.MatchString(rimeName) {
			return report, errors.New("Rime 词库请使用英文字母开头的字母、数字、短横线或下划线文件名，后缀为 .dict.yaml")
		}
	}
	if inputFormat == "self" {
		report.Imported, err = inspectTransferWords(input, outputFormat != "self")
		if err != nil {
			return report, err
		}
	}
	temp, err := os.CreateTemp(filepath.Dir(output), ".freetype-convert-*"+format.Extension)
	if err != nil {
		return report, err
	}
	name := temp.Name()
	defer os.Remove(name)
	if err := temp.Close(); err != nil {
		return report, err
	}
	if inputFormat == "self" && outputFormat == "self" {
		data, readErr := os.ReadFile(input)
		if readErr != nil {
			return report, readErr
		}
		if err := os.WriteFile(name, data, 0600); err != nil {
			return report, err
		}
		report.Exported = report.Imported
	} else {
		bounded, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		report, err = runDictionaryConverter(bounded, resources, "-i", inputFormat, "-o", outputFormat, "-F", "213 \tnyyy", "-O", name, input)
		if err != nil {
			return report, err
		}
	}
	if report.Exported <= 0 {
		return report, errors.New("目标格式没有生成有效词条；原文件已保留")
	}
	info, err := os.Stat(name)
	if err != nil || info.Size() == 0 {
		return report, errors.New("转换组件没有生成有效文件；原文件已保留")
	}
	if outputFormat == "rime" {
		data, err := os.ReadFile(name)
		if err != nil {
			return report, err
		}
		header := fmt.Sprintf("# Rime dictionary\n# encoding: utf-8\n---\nname: %s\nversion: \"1\"\nsort: by_weight\nuse_preset_vocabulary: false\n...\n", rimeName)
		if err := os.WriteFile(name, append([]byte(header), data...), 0600); err != nil {
			return report, err
		}
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	return report, os.Rename(name, output)
}
