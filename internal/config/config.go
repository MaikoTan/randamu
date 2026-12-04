// Package config loads, merges and validates randamu configuration.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Source describes one fetch source.
type Source struct {
	// Type is one of bookmarks, search or recommended.
	Type string `json:"type"`
	// Restrict is only used by bookmarks and is either public or private.
	Restrict string `json:"restrict,omitempty"`
	// Tag is only used by search.
	Tag          string `json:"tag,omitempty"`
	SearchTarget string `json:"search_target,omitempty"`
	Sort         string `json:"sort,omitempty"`
	Duration     string `json:"duration,omitempty"`
	// Tags is a multi-tag query for lolicon/konachan/danbooru sources.
	Tags []string `json:"tags,omitempty"`
	// Rating is the content rating filter: safe, questionable or explicit.
	Rating string `json:"rating,omitempty"`
	// Random picks a random page instead of paging through results.
	Random bool `json:"random,omitempty"`
	// APIBase overrides the API root of the source.
	APIBase string `json:"api_base,omitempty"`
	// Limit is the maximum number of works handled per run for this source.
	Limit int `json:"limit,omitempty"`
}

// Config is the complete program configuration.
type Config struct {
	ImagesDir    string `json:"images_dir"`
	StateDir     string `json:"state_dir"`
	Proxy        string `json:"proxy"`
	UserID       int64  `json:"user_id"`
	Concurrency  int    `json:"concurrency"`
	MaxRetries   int    `json:"max_retries"`
	MaxPageCount int    `json:"max_page_count"`
	SkipAI       bool   `json:"skip_ai"`
	SkipR18      bool   `json:"skip_r18"`
	SkipR18G     bool   `json:"skip_r18g"`
	// SkipQR, SkipMosaic and SkipBlur reject non-illustration images by
	// content analysis after download: QR-code posters, mosaic-censored
	// works and fully blurred paid-site teasers.
	SkipQR     bool `json:"skip_qr"`
	SkipMosaic bool `json:"skip_mosaic"`
	SkipBlur   bool `json:"skip_blur"`
	// SkipPromoText rejects pages whose overlaid text advertises a paid site
	// (Fanbox, Fantia, ...). It uses the optional tesseract binary and is
	// skipped when tesseract is not in PATH.
	SkipPromoText bool `json:"skip_promo_text"`
	// QRMinCoverage is the share of the image a QR code must cover before
	// the image is rejected (default 0.02).
	QRMinCoverage float64 `json:"qr_min_coverage"`
	// MergeVariations combines the pages of one work that look like variations
	// of the same picture (差分) into animated PNGs, and removes the individual
	// pages. A work may contain several variation sets and standalone pages.
	MergeVariations        bool    `json:"merge_variations"`
	VariationMinSimilarity float64 `json:"variation_min_similarity"`
	VariationDelayMS       int     `json:"variation_delay_ms"`
	// VariationCharacterMatch also merges pages when the main character keeps
	// the same clothing and hair colors in the same place, even if the
	// background or framing changed. It ignores neutral background colors, so
	// it still works when the face is hidden.
	VariationCharacterMatch bool `json:"variation_match_character"`
	// MaxSizeMB caps the total size of the downloaded files, in MiB. When the
	// directory grows past it, the oldest files are deleted first. 0 (the
	// default) disables the check.
	MaxSizeMB int64 `json:"max_size_mb"`
	// MaxAgeDays deletes downloaded files older than this many days. 0 (the
	// default) disables the check. Both limits keep only files randamu itself
	// downloaded; anything else in the directory is left alone.
	MaxAgeDays int `json:"max_age_days"`
	// WebP 为 true 时把下载的 JPEG/PNG 转码为 WebP 以节省空间（默认开启）。
	// GIF（可能是动图）与已是 WebP 的文件保持原样。
	WebP bool `json:"webp"`
	// WebPQuality 是转码质量（1-100，默认 85）。
	WebPQuality int `json:"webp_quality"`
	// WallpaperPortrait 为 true 时，把下载的竖向图片原地转成横向壁纸：
	// 宽高比低于 WallpaperPortraitAspect 的图先按人脸位置裁出 4:3 条带，
	// 其余竖向图整图缩放到 WallpaperWidth x WallpaperHeight，
	// 两侧用原图放大模糊压暗后填充，避免桌面幻灯片出现黑边或只露中心。
	// 已是横向的图（含 APNG/GIF 动图）不受影响。
	WallpaperPortrait       bool     `json:"wallpaper_portrait"`
	WallpaperWidth          int      `json:"wallpaper_width"`
	WallpaperHeight         int      `json:"wallpaper_height"`
	WallpaperPortraitAspect float64  `json:"wallpaper_portrait_aspect"`
	BlacklistTags           []string `json:"blacklist_tags"`
	APIRequestsPerSecond    float64  `json:"api_requests_per_second"`
	Sources                 []Source `json:"sources"`
}

// Default returns the built-in default configuration.
func Default() *Config {
	return &Config{
		ImagesDir:               DefaultImagesDir(),
		StateDir:                DefaultStateDir(),
		Concurrency:             4,
		MaxRetries:              3,
		MaxPageCount:            10,
		SkipAI:                  true,
		SkipR18:                 true,
		SkipR18G:                true,
		SkipQR:                  true,
		SkipMosaic:              true,
		SkipBlur:                true,
		SkipPromoText:           true,
		QRMinCoverage:           0.02,
		MergeVariations:         true,
		VariationMinSimilarity:  0.9,
		VariationDelayMS:        1000,
		VariationCharacterMatch: true,
		WebP:                    true,
		WebPQuality:             85,
		WallpaperWidth:          1920,
		WallpaperHeight:         1080,
		WallpaperPortraitAspect: 0.8,
		BlacklistTags:           []string{"漫画", "講座", "描き方", "MMD", "3D", "3Dカスタム少女"},
		APIRequestsPerSecond:    2,
		Sources: []Source{
			{Type: "bookmarks", Restrict: "public", Limit: 100},
			{Type: "bookmarks", Restrict: "private", Limit: 100},
			{Type: "recommended", Limit: 100},
		},
	}
}

// Load reads the configuration file; an empty path returns the defaults.
// When explicit is true, a missing file is an error.
func Load(path string, explicit bool) (*Config, error) {
	cfg := Default()
	if path == "" {
		return cfg, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) && !explicit {
			return cfg, nil
		}
		return nil, fmt.Errorf("read config file %s: %w", path, err)
	}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config file %s: %w", path, err)
	}
	return cfg, nil
}

// ResolvePath resolves the config path and reports whether it was set explicitly.
func ResolvePath(flagValue string) (path string, explicit bool) {
	if flagValue != "" {
		return flagValue, true
	}
	if v := os.Getenv("RANDAMU_CONFIG"); v != "" {
		return v, true
	}
	return filepath.Join(xdgConfigHome(), "randamu", "config.json"), false
}

// ApplyEnv overrides configuration with RANDAMU_* environment variables.
func (c *Config) ApplyEnv() {
	if v := os.Getenv("RANDAMU_IMAGES_DIR"); v != "" {
		c.ImagesDir = v
	}
	if v := os.Getenv("RANDAMU_STATE_DIR"); v != "" {
		c.StateDir = v
	}
	if v := os.Getenv("RANDAMU_PROXY"); v != "" {
		c.Proxy = v
	}
	if v := strings.TrimSpace(os.Getenv("RANDAMU_WEBP")); v != "" {
		switch strings.ToLower(v) {
		case "0", "false", "no", "off":
			c.WebP = false
		case "1", "true", "yes", "on":
			c.WebP = true
		}
	}
}

// Validate checks the configuration and fills in defaults for missing fields.
func (c *Config) Validate() error {
	var err error
	if c.ImagesDir, err = expandHome(c.ImagesDir); err != nil {
		return err
	}
	if c.StateDir, err = expandHome(c.StateDir); err != nil {
		return err
	}
	if c.ImagesDir == "" {
		return fmt.Errorf("images_dir must not be empty")
	}
	if c.StateDir == "" {
		return fmt.Errorf("state_dir must not be empty")
	}
	if c.Concurrency < 1 {
		return fmt.Errorf("concurrency must be greater than 0")
	}
	if c.MaxRetries < 1 {
		return fmt.Errorf("max_retries must be greater than 0")
	}
	if c.APIRequestsPerSecond <= 0 {
		c.APIRequestsPerSecond = 2
	}
	if c.VariationMinSimilarity <= 0 || c.VariationMinSimilarity > 1 {
		c.VariationMinSimilarity = 0.9
	}
	if c.QRMinCoverage <= 0 || c.QRMinCoverage > 1 {
		c.QRMinCoverage = 0.02
	}
	if c.VariationDelayMS <= 0 {
		c.VariationDelayMS = 1000
	}
	if c.WebPQuality <= 0 || c.WebPQuality > 100 {
		c.WebPQuality = 85
	}
	if c.WallpaperPortrait {
		if c.WallpaperWidth <= 0 {
			c.WallpaperWidth = 1920
		}
		if c.WallpaperHeight <= 0 {
			c.WallpaperHeight = 1080
		}
		if c.WallpaperPortraitAspect <= 0 || c.WallpaperPortraitAspect >= 1 {
			c.WallpaperPortraitAspect = 0.8
		}
	}
	if c.MaxSizeMB < 0 || c.MaxAgeDays < 0 {
		return fmt.Errorf("max_size_mb and max_age_days must not be negative")
	}
	for i := range c.Sources {
		s := &c.Sources[i]
		if s.Limit <= 0 {
			s.Limit = 100
		}
		switch s.Type {
		case "bookmarks":
			if s.Restrict == "" {
				s.Restrict = "public"
			}
			if s.Restrict != "public" && s.Restrict != "private" {
				return fmt.Errorf("sources[%d]: restrict must be public or private", i)
			}
		case "search":
			if s.Tag == "" {
				return fmt.Errorf("sources[%d]: search source requires a tag", i)
			}
			if s.SearchTarget == "" {
				s.SearchTarget = "exact_match_for_tags"
			}
			if s.Sort == "" {
				s.Sort = "popular_desc"
			}
		case "lolicon", "konachan", "danbooru":
			if s.Rating != "" {
				switch s.Rating {
				case "safe", "questionable", "explicit":
				default:
					return fmt.Errorf("sources[%d]: rating must be safe, questionable or explicit", i)
				}
			}
		case "recommended":
		default:
			return fmt.Errorf("sources[%d]: unknown source type %q", i, s.Type)
		}
	}
	return nil
}

// DefaultImagesDir returns the default image directory.
func DefaultImagesDir() string {
	return filepath.Join(xdgDataHome(), "randamu", "images")
}

// DefaultStateDir returns the default state directory.
func DefaultStateDir() string {
	return filepath.Join(xdgStateHome(), "randamu")
}

func xdgDataHome() string {
	if v := os.Getenv("XDG_DATA_HOME"); v != "" {
		return v
	}
	return filepath.Join(homeDir(), ".local", "share")
}

func xdgStateHome() string {
	if v := os.Getenv("XDG_STATE_HOME"); v != "" {
		return v
	}
	return filepath.Join(homeDir(), ".local", "state")
}

func xdgConfigHome() string {
	if v := os.Getenv("XDG_CONFIG_HOME"); v != "" {
		return v
	}
	return filepath.Join(homeDir(), ".config")
}

func homeDir() string {
	if v := os.Getenv("HOME"); v != "" {
		return v
	}
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return "."
}

// expandHome expands a leading ~ in a path.
func expandHome(p string) (string, error) {
	if p == "~" {
		return homeDir(), nil
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(homeDir(), p[2:]), nil
	}
	return p, nil
}
