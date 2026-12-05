package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/oubigfa/freetype/windows/app/mascot"
)

type mascotBackup struct {
	Settings mascot.Settings    `json:"settings"`
	Cats     []mascot.CustomCat `json:"cats"`
	Image    []byte             `json:"image,omitempty"`
}

func (s *settings) exportMascotBackup() (json.RawMessage, error) {
	preferences, ok := mascot.TryLoadSettings(s.mascotDir())
	if !ok {
		return nil, fmt.Errorf("吉祥物设置无法读取")
	}
	cats, ok := mascot.TryLoadCustomCats(s.mascotDir())
	if !ok {
		return nil, fmt.Errorf("自定义猫无法读取")
	}
	backup := mascotBackup{Settings: preferences, Cats: cats}
	if preferences.ImageFile != "" {
		if filepath.Base(preferences.ImageFile) != preferences.ImageFile {
			return nil, fmt.Errorf("吉祥物图片路径无效")
		}
		var err error
		backup.Image, err = os.ReadFile(filepath.Join(s.mascotDir(), "images", preferences.ImageFile))
		if err != nil {
			return nil, err
		}
	}
	return json.Marshal(backup)
}

func (s *settings) restoreMascotBackup(raw []byte) error {
	var document struct {
		Mascot *mascotBackup `json:"mascot"`
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		return err
	}
	if document.Mascot == nil {
		return nil
	}
	backup := document.Mascot
	if err := os.MkdirAll(s.mascotDir(), 0755); err != nil {
		return err
	}
	if len(backup.Image) > 0 {
		file, err := os.CreateTemp(s.mascotDir(), "restore-image-*.png")
		if err != nil {
			return err
		}
		name := file.Name()
		defer os.Remove(name)
		if _, err = file.Write(backup.Image); err != nil {
			file.Close()
			return err
		}
		file.Close()
		backup.Settings.ImageFile, err = mascot.ImportImage(s.mascotDir(), name)
		if err != nil {
			return err
		}
	}
	if err := mascot.SaveCustomCats(s.mascotDir(), backup.Cats); err != nil {
		return err
	}
	return mascot.SaveSettings(s.mascotDir(), backup.Settings)
}
