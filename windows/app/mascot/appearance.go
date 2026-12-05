package mascot

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"

	"golang.org/x/image/draw"
)

type Appearance struct {
	ID, Name string
	Hidden   bool
}

var Appearances = []Appearance{
	{ID: "7paws", Name: "7paws · 3D 小猫"},
	{ID: "image", Name: "自定义图片", Hidden: true},
}

func ImportImage(dataDir, source string) (string, error) {
	file, err := os.Open(source)
	if err != nil {
		return "", err
	}
	defer file.Close()
	config, _, err := image.DecodeConfig(file)
	if err != nil || config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > 40_000_000 {
		return "", fmt.Errorf("请选择不超过 4000 万像素的 PNG、JPEG 或 WebP 图片")
	}
	if _, err := file.Seek(0, 0); err != nil {
		return "", err
	}
	decoded, _, err := image.Decode(file)
	if err != nil {
		return "", err
	}
	width, height := config.Width, config.Height
	if max(width, height) > 768 {
		width, height = max(1, width*768/max(width, height)), max(1, height*768/max(width, height))
	}
	resized := image.NewNRGBA(image.Rect(0, 0, width, height))
	draw.CatmullRom.Scale(resized, resized.Bounds(), decoded, decoded.Bounds(), draw.Src, nil)
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, resized); err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded.Bytes())
	name := fmt.Sprintf("%x.png", digest[:12])
	return name, writeFileAtomic(filepath.Join(dataDir, "images", name), encoded.Bytes())
}

func ImageSource(dataDir, name string) (string, error) {
	if name == "" {
		return "", nil
	}
	if filepath.Base(name) != name || filepath.Ext(name) != ".png" {
		return "", fmt.Errorf("图片文件名无效")
	}
	data, err := os.ReadFile(filepath.Join(dataDir, "images", name))
	if err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(data), nil
}
