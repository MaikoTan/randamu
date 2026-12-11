// Command randamu periodically and idempotently downloads pixiv images to a local directory.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/MaikoTan/randamu/internal/analyze"
	"github.com/MaikoTan/randamu/internal/config"
	"github.com/MaikoTan/randamu/internal/download"
	"github.com/MaikoTan/randamu/internal/face"
	"github.com/MaikoTan/randamu/internal/filter"
	"github.com/MaikoTan/randamu/internal/manage"
	"github.com/MaikoTan/randamu/internal/pixiv"
	"github.com/MaikoTan/randamu/internal/promo"
	"github.com/MaikoTan/randamu/internal/retention"
	"github.com/MaikoTan/randamu/internal/source"
	"github.com/MaikoTan/randamu/internal/state"
	"github.com/MaikoTan/randamu/internal/variation"
	"github.com/MaikoTan/randamu/internal/wallpaper"
)

// version is injected at build time via ldflags.
var version = "dev"

func main() {
	os.Exit(run())
}

func run() int {
	// manage 子命令只读扫描已下载图片，不触碰网络与下载状态。
	if len(os.Args) > 1 && os.Args[1] == "manage" {
		return runManage(os.Args[2:])
	}
	fs := flag.NewFlagSet("randamu", flag.ContinueOnError)
	var (
		configFlag  = fs.String("config", "", "path to the config file")
		imagesDir   = fs.String("images-dir", "", "image download directory")
		stateDir    = fs.String("state-dir", "", "state directory")
		proxyFlag   = fs.String("proxy", "", "HTTP proxy URL")
		concurrency = fs.Int("concurrency", 0, "number of concurrent downloads")
		tokenFile   = fs.String("refresh-token-file", "", "path to the refresh token file")
		dryRun      = fs.Bool("dry-run", false, "list what would be downloaded without writing files")
		logLevel    = fs.String("log-level", "info", "log level: debug|info|warn|error")
		showVersion = fs.Bool("version", false, "print the version")
		webpFlag    = fs.String("webp", "", "convert downloads to WebP: on|off (default on)")
		webpQuality = fs.Int("webp-quality", 0, "WebP quality 1-100 (default 85)")
	)
	var sourceFlags multiFlag
	fs.Var(&sourceFlags, "source", "only process this source type (repeatable)")
	if err := fs.Parse(os.Args[1:]); err != nil {
		return 2
	}
	if *showVersion {
		fmt.Println(version)
		return 0
	}

	logger := newLogger(*logLevel)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfgPath, explicit := config.ResolvePath(*configFlag)
	cfg, err := config.Load(cfgPath, explicit)
	if err != nil {
		logger.Error("failed to load config", "error", err)
		return 2
	}
	cfg.ApplyEnv()
	if *imagesDir != "" {
		cfg.ImagesDir = *imagesDir
	}
	if *stateDir != "" {
		cfg.StateDir = *stateDir
	}
	if *proxyFlag != "" {
		cfg.Proxy = *proxyFlag
	}
	if *concurrency > 0 {
		cfg.Concurrency = *concurrency
	}
	if *webpFlag != "" {
		switch strings.ToLower(*webpFlag) {
		case "on", "1", "true", "yes":
			cfg.WebP = true
		case "off", "0", "false", "no":
			cfg.WebP = false
		default:
			logger.Error("invalid --webp value", "value", *webpFlag)
			return 2
		}
	}
	if *webpQuality > 0 {
		cfg.WebPQuality = *webpQuality
	}
	if err := cfg.Validate(); err != nil {
		logger.Error("invalid config", "error", err)
		return 2
	}

	httpClient, err := newHTTPClient(cfg.Proxy)
	if err != nil {
		logger.Error("failed to create HTTP client", "error", err)
		return 2
	}
	logger.Info("HTTP client created", "proxy", cfg.Proxy)

	// pixiv 图源才需要 refresh token 与登录；仅使用 lolicon/konachan/danbooru
	// 等无需认证的图源时不要求 token。
	sources := filterSources(cfg.Sources, sourceFlags)
	if len(sources) == 0 {
		logger.Error("no sources to process")
		return 2
	}
	needPixiv := false
	for _, src := range sources {
		if isPixivType(src.Type) {
			needPixiv = true
			break
		}
	}

	var client *pixiv.Client
	var userID int64
	if needPixiv {
		token, err := pixiv.ResolveRefreshToken(*tokenFile, cfg.StateDir)
		if err != nil {
			logger.Error("failed to resolve refresh_token", "error", err)
			return 3
		}
		client, err = pixiv.New(pixiv.Options{
			HTTPClient:        httpClient,
			MaxRetries:        cfg.MaxRetries,
			RequestsPerSecond: cfg.APIRequestsPerSecond,
			TokenFile:         filepath.Join(cfg.StateDir, "refresh_token"),
			Logger:            logger,
		})
		if err != nil {
			logger.Error("failed to initialize pixiv client", "error", err)
			return 1
		}
		if err := client.Login(ctx, token); err != nil {
			logger.Error("failed to log in to pixiv", "error", err)
			return 3
		}
		userID = cfg.UserID
		if userID == 0 {
			userID = client.UserID()
		}
	}

	st, err := state.Load(cfg.StateDir)
	if err != nil {
		logger.Warn("state file unusable, resetting", "error", err)
	}

	release, err := state.Lock(cfg.StateDir)
	if err != nil {
		logger.Error("failed to acquire instance lock", "error", err)
		return 1
	}
	defer release()

	downloadOpts := download.Options{
		Dir:           cfg.ImagesDir,
		MaxRetries:    cfg.MaxRetries,
		UserAgent:     pixiv.DefaultUserAgent,
		Referer:       pixiv.DefaultReferer,
		AllowedHosts:  imageHostsFor(sources),
		HTTPClient:    httpClient,
		Logger:        logger,
		ConvertWebP:   cfg.WebP,
		WebPQuality:   cfg.WebPQuality,
		EmbedMetadata: true,
	}
	// 竖图转壁纸：人脸检测器加载失败时降级为「不转换」，不影响下载。
	// 变体合并开启时禁用壁纸转换——转换会把页面改成统一分辨率，
	// 破坏合并对不同尺寸的检测。
	if cfg.WallpaperPortrait && !(cfg.MergeVariations && !cfg.WebP) {
		det, err := face.New()
		if err != nil {
			logger.Warn("face detector unavailable; wallpaper transform disabled", "error", err)
		} else {
			downloadOpts.Wallpaper = &wallpaper.Options{
				Width:          cfg.WallpaperWidth,
				Height:         cfg.WallpaperHeight,
				PortraitAspect: cfg.WallpaperPortraitAspect,
				Face:           det,
				Log:            logger,
			}
		}
	}
	if cfg.SkipQR || cfg.SkipMosaic || cfg.SkipBlur || cfg.SkipPromoText {
		analyzeOpts := analyze.Options{
			QR:            cfg.SkipQR,
			Mosaic:        cfg.SkipMosaic,
			Blur:          cfg.SkipBlur,
			QRMinCoverage: cfg.QRMinCoverage,
		}
		downloadOpts.Analyze = func(path string) error {
			res := analyze.CheckFile(path, analyzeOpts)
			if res.DecodeErr != nil {
				// Analysis is best-effort: undecodable files (WebP) are kept.
				logger.Debug("content analysis skipped", "file", path, "error", res.DecodeErr)
				return nil
			}
			if res.Skip {
				return errors.New(res.Reason)
			}
			if cfg.SkipPromoText {
				kw, err := promo.Scan(path, promo.DefaultKeywords)
				switch {
				case errors.Is(err, promo.ErrUnavailable):
					logger.Debug("promo text check skipped: tesseract not in PATH", "file", path)
				case err != nil:
					logger.Debug("promo text check failed", "file", path, "error", err)
				case kw != "":
					return fmt.Errorf("promotional text mentions %q", kw)
				}
			}
			return nil
		}
	}
	downloader := download.New(downloadOpts)
	filterOpts := filter.Options{
		SkipAI:       cfg.SkipAI,
		SkipR18:      cfg.SkipR18,
		SkipR18G:     cfg.SkipR18G,
		MaxPageCount: cfg.MaxPageCount,
		Blacklist:    cfg.BlacklistTags,
	}

	merge := cfg.MergeVariations && !cfg.WebP

	failures := 0
	for _, src := range sources {
		if ctx.Err() != nil {
			break
		}
		n, err := runSource(ctx, client, httpClient, userID, st, cfg, src, downloader, filterOpts, merge, logger, *dryRun)
		failures += n
		if err != nil {
			logger.Error("source failed", "source", sourceKey(src), "error", err)
			failures++
		}
	}

	if cfg.MaxSizeMB > 0 || cfg.MaxAgeDays > 0 {
		deleted, err := retention.Prune(cfg.ImagesDir, retention.Options{
			MaxSizeMB:  cfg.MaxSizeMB,
			MaxAgeDays: cfg.MaxAgeDays,
		}, time.Now(), *dryRun, logger)
		if err != nil {
			logger.Error("retention failed", "error", err)
			failures++
		}
		if len(deleted) > 0 {
			logger.Info("retention removed files", "count", len(deleted), "dry_run", *dryRun)
		}
	}

	if !*dryRun {
		if err := st.Save(cfg.StateDir); err != nil {
			logger.Error("failed to save state", "error", err)
			return 1
		}
	}

	if ctx.Err() != nil {
		logger.Info("interrupted; cursors for unfinished pages were kept")
		return 0
	}
	if failures > 0 {
		logger.Warn("some jobs failed", "count", failures)
		return 4
	}
	logger.Info("done")
	return 0
}

// runManage 实现 `randamu manage list|search`：只读扫描图片目录，
// 按内嵌元信息输出 JSON Lines。不会创建 HTTP 客户端或获取实例锁。
func runManage(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: randamu manage list|search|stats|duplicates|delete|verify|repair|export [options]")
		return 2
	}
	cmd := args[0]
	switch cmd {
	case "list", "search":
	case "stats", "duplicates":
		return runManageStats(cmd, args[1:])
	case "delete":
		return runManageDelete(args[1:])
	case "verify":
		return runManageVerify(args[1:])
	case "repair":
		return runManageRepair(args[1:])
	case "export":
		return runManageExport(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "manage: unknown subcommand %q (want list, search, stats, duplicates, delete, verify, repair or export)\n", cmd)
		return 2
	}
	fs := flag.NewFlagSet("randamu manage "+cmd, flag.ContinueOnError)
	var (
		configFlag = fs.String("config", "", "path to the config file")
		imagesDir  = fs.String("images-dir", "", "image download directory")
		limit      = fs.Int("limit", 0, "maximum number of images to show")
		source     = fs.String("source", "", "filter by source (substring, case-insensitive)")
		id         = fs.Int64("id", 0, "filter by work id")
		tag        = fs.String("tag", "", "filter by exact tag (case-insensitive)")
		author     = fs.String("author", "", "filter by author (substring)")
		title      = fs.String("title", "", "filter by title (substring)")
		keyword    = fs.String("keyword", "", "search all text fields (substring)")
		sortBy     = fs.String("sort", "", "sort by: downloaded|id|name|title")
		desc       = fs.Bool("desc", false, "descending order (default: newest first for downloaded, ascending otherwise)")
		format     = fs.String("format", manage.FormatJSONL, "output format: jsonl|table")
		count      = fs.Bool("count", false, "print only the number of matching images")
	)
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	dir, ok := manageImagesDir(*imagesDir, *configFlag)
	if !ok {
		return 2
	}
	query := manage.Query{
		Source: *source, ID: *id, Tag: *tag, Author: *author, Title: *title,
		Keyword: *keyword, Sort: *sortBy, Limit: *limit,
	}
	if *desc {
		v := true
		query.Desc = &v
	}
	files, err := manage.Scan(dir, query)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if *count {
		fmt.Println(len(files))
		return 0
	}
	switch *format {
	case manage.FormatJSONL:
		err = manage.WriteJSONLines(os.Stdout, files)
	case manage.FormatTable:
		err = manage.WriteTable(os.Stdout, files)
	default:
		fmt.Fprintf(os.Stderr, "manage: unknown format %q (want jsonl or table)\n", *format)
		return 2
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "manage:", err)
		return 1
	}
	return 0
}

// runManageExport 实现 `manage export`：把扫描到的图片清单导出为
// CSV（默认）、JSON Lines 或 JSON 数组。过滤与排序参数与 list/search 相同。
func runManageExport(args []string) int {
	fs := flag.NewFlagSet("randamu manage export", flag.ContinueOnError)
	var (
		configFlag = fs.String("config", "", "path to the config file")
		imagesDir  = fs.String("images-dir", "", "image download directory")
		format     = fs.String("format", "csv", "output format: csv|jsonl|json")
		output     = fs.String("output", "", "write to this file instead of stdout (use - for stdout)")
		bom        = fs.Bool("bom", false, "prefix CSV with a UTF-8 BOM (for Excel)")
		source     = fs.String("source", "", "filter by source (substring, case-insensitive)")
		id         = fs.Int64("id", 0, "filter by work id")
		tag        = fs.String("tag", "", "filter by exact tag (case-insensitive)")
		author     = fs.String("author", "", "filter by author (substring)")
		title      = fs.String("title", "", "filter by title (substring)")
		keyword    = fs.String("keyword", "", "search all text fields (substring)")
		sortBy     = fs.String("sort", "", "sort by: downloaded|id|name|title")
		desc       = fs.Bool("desc", false, "descending order (default: newest first for downloaded, ascending otherwise)")
		limit      = fs.Int("limit", 0, "maximum number of images to export")
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	formatName := strings.ToLower(*format)
	switch formatName {
	case "csv", "jsonl", "json":
	default:
		fmt.Fprintf(os.Stderr, "manage: unknown format %q (want csv, jsonl or json)\n", *format)
		return 2
	}
	if *bom && formatName != "csv" {
		fmt.Fprintln(os.Stderr, "manage: --bom only applies to csv")
		return 2
	}
	dir, ok := manageImagesDir(*imagesDir, *configFlag)
	if !ok {
		return 2
	}
	query := manage.Query{
		Source: *source, ID: *id, Tag: *tag, Author: *author, Title: *title,
		Keyword: *keyword, Sort: *sortBy, Limit: *limit,
	}
	if *desc {
		v := true
		query.Desc = &v
	}
	files, err := manage.Scan(dir, query)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}

	var out io.Writer = os.Stdout
	if *output != "" && *output != "-" {
		f, err := os.Create(*output)
		if err != nil {
			fmt.Fprintln(os.Stderr, "manage:", err)
			return 1
		}
		defer f.Close()
		out = f
	}
	if *bom {
		if _, err := out.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
			fmt.Fprintln(os.Stderr, "manage:", err)
			return 1
		}
	}
	switch formatName {
	case "csv":
		err = manage.WriteCSV(out, files)
	case "jsonl":
		err = manage.WriteJSONLines(out, files)
	case "json":
		err = manage.WriteJSON(out, files)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "manage:", err)
		return 1
	}
	return 0
}

// runManageDelete 实现 `manage delete`：默认 dry-run，只有 --apply 才删除。
// 仅处理带 randamu 元信息的图片；--duplicates 时按内容哈希删除重复副本，
// 否则按与 search 相同的过滤条件删除命中的图片。
func runManageDelete(args []string) int {
	fs := flag.NewFlagSet("randamu manage delete", flag.ContinueOnError)
	var (
		configFlag = fs.String("config", "", "path to the config file")
		imagesDir  = fs.String("images-dir", "", "image download directory")
		duplicates = fs.Bool("duplicates", false, "delete byte-identical duplicates, keeping the oldest of each group")
		apply      = fs.Bool("apply", false, "actually delete files (default: dry-run)")
		source     = fs.String("source", "", "filter by source (substring, case-insensitive)")
		id         = fs.Int64("id", 0, "filter by work id")
		tag        = fs.String("tag", "", "filter by exact tag (case-insensitive)")
		author     = fs.String("author", "", "filter by author (substring)")
		title      = fs.String("title", "", "filter by title (substring)")
		keyword    = fs.String("keyword", "", "search all text fields (substring)")
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dir, ok := manageImagesDir(*imagesDir, *configFlag)
	if !ok {
		return 2
	}
	query := manage.Query{
		Source: *source, ID: *id, Tag: *tag, Author: *author, Title: *title, Keyword: *keyword,
	}
	files, err := manage.Scan(dir, query)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	var plan manage.DeletePlan
	if *duplicates {
		st, err := manage.CollectStats(files, 1)
		if err != nil {
			fmt.Fprintln(os.Stderr, "manage:", err)
			return 1
		}
		plan = manage.PlanDuplicateDeletes(st.Duplicates)
	} else {
		if query.Source == "" && query.ID == 0 && query.Tag == "" && query.Author == "" && query.Title == "" && query.Keyword == "" {
			fmt.Fprintln(os.Stderr, "manage: delete without --duplicates needs at least one filter (use --help)")
			return 2
		}
		plan = manage.PlanFilterDeletes(files)
	}
	if err := manage.CheckDeletePlan(plan, dir); err != nil {
		fmt.Fprintln(os.Stderr, "manage:", err)
		return 1
	}
	if !*apply {
		fmt.Printf("dry-run: %d file(s) would be deleted\n", len(plan.Delete))
		for _, p := range plan.Delete {
			fmt.Println("delete", p)
		}
		for _, p := range plan.Keep {
			fmt.Println("keep  ", p)
		}
		return 0
	}
	deleted, errs := manage.ApplyDeletes(plan)
	for _, p := range deleted {
		fmt.Println("deleted", p)
	}
	for _, err := range errs {
		fmt.Fprintln(os.Stderr, "manage:", err)
	}
	if len(errs) > 0 {
		return 1
	}
	return 0
}

// manageImagesDir 按 --images-dir > config 的优先级解析图片目录。
func manageImagesDir(flagDir, configFlag string) (string, bool) {
	dir := flagDir
	if dir == "" {
		cfgPath, _ := config.ResolvePath(configFlag)
		cfg, err := config.Load(cfgPath, false)
		if err != nil {
			fmt.Fprintln(os.Stderr, "manage:", err)
			return "", false
		}
		cfg.ApplyEnv()
		dir = cfg.ImagesDir
	}
	if dir == "" {
		fmt.Fprintln(os.Stderr, "manage: no images directory configured")
		return "", false
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "manage:", err)
		return "", false
	}
	return dir, true
}

// runManageVerify 实现 `manage verify`：只读完整性检查，输出人读摘要。
func runManageVerify(args []string) int {
	fs := flag.NewFlagSet("randamu manage verify", flag.ContinueOnError)
	var (
		configFlag = fs.String("config", "", "path to the config file")
		imagesDir  = fs.String("images-dir", "", "image download directory")
		jsonOut    = fs.Bool("json", false, "output the full report as JSON instead of a summary")
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dir, ok := manageImagesDir(*imagesDir, *configFlag)
	if !ok {
		return 2
	}
	rep, err := manage.Verify(dir, time.Now())
	if err != nil {
		fmt.Fprintln(os.Stderr, "manage:", err)
		return 1
	}
	if *jsonOut {
		if err := manage.WriteJSON(os.Stdout, rep); err != nil {
			fmt.Fprintln(os.Stderr, "manage:", err)
			return 1
		}
	} else {
		fmt.Print(rep.Format())
	}
	return 0
}

// runManageRepair 实现 `manage repair`：为没有元信息的历史图片回填
// 能从文件名恢复的字段（来源、作品 ID、页序号、下载时间近似值）。
// 默认 dry-run，只有 --apply 才写文件。
func runManageRepair(args []string) int {
	fs := flag.NewFlagSet("randamu manage repair", flag.ContinueOnError)
	var (
		configFlag = fs.String("config", "", "path to the config file")
		imagesDir  = fs.String("images-dir", "", "image download directory")
		apply      = fs.Bool("apply", false, "actually write metadata (default: dry-run)")
		jsonOut    = fs.Bool("json", false, "output the full report as JSON")
		showPlan   = fs.Int("show-plan", 10, "number of planned files to show in the summary (0 for all)")
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dir, ok := manageImagesDir(*imagesDir, *configFlag)
	if !ok {
		return 2
	}
	rep, err := manage.PlanRepair(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "manage:", err)
		return 1
	}
	if *apply {
		manage.ApplyRepair(&rep)
	}
	if *jsonOut {
		if err := manage.WriteJSON(os.Stdout, rep); err != nil {
			fmt.Fprintln(os.Stderr, "manage:", err)
			return 1
		}
	} else {
		fmt.Print(rep.Format(*showPlan))
	}
	if rep.Errors > 0 {
		return 1
	}
	return 0
}

// runManageStats 实现 stats / duplicates：只读汇总已下载图片，
// 输出单个 JSON 对象/数组。目录解析逻辑与 runManage 保持一致。
func runManageStats(cmd string, args []string) int {
	fs := flag.NewFlagSet("randamu manage "+cmd, flag.ContinueOnError)
	configFlag := fs.String("config", "", "path to the config file")
	imagesDir := fs.String("images-dir", "", "image download directory")
	topTagsPtr := fs.Int("top-tags", 20, "number of top tags to include in stats (0 for all)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	topTags := *topTagsPtr
	dir, ok := manageImagesDir(*imagesDir, *configFlag)
	if !ok {
		return 2
	}
	files, err := manage.Scan(dir, manage.Query{})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	st, err := manage.CollectStats(files, topTags)
	if err != nil {
		fmt.Fprintln(os.Stderr, "manage:", err)
		return 1
	}
	var out any = st
	if cmd == "duplicates" {
		out = st.Duplicates
	}
	if err := manage.WriteJSON(os.Stdout, out); err != nil {
		fmt.Fprintln(os.Stderr, "manage:", err)
		return 1
	}
	return 0
}

// runSource processes one source until the per-run limit or the last page.
func runSource(
	ctx context.Context,
	client *pixiv.Client,
	httpClient *http.Client,
	userID int64,
	st *state.State,
	cfg *config.Config,
	src config.Source,
	d *download.Downloader,
	filterOpts filter.Options,
	merge bool,
	logger *slog.Logger,
	dryRun bool,
) (int, error) {
	key := sourceKey(src)
	processed := 0
	failures := 0

	srcImpl, err := newSource(src, client, httpClient, userID, st, logger)
	if err != nil {
		return failures, err
	}

	for processed < src.Limit {
		page, err := srcImpl.Fetch(ctx, st.Cursors[key])
		if err != nil {
			return failures, err
		}

		if len(page.Works) == 0 {
			// No more content: reset the cursor so the next run starts from the newest items.
			delete(st.Cursors, key)
			break
		}

		var jobs []download.Job
		// pageNames tracks the files of each multi-page work so its variation
		// sets can be merged into APNGs after this page of jobs completes.
		pageNames := make(map[int64][]string)
		for _, work := range page.Works {
			if processed >= src.Limit {
				break
			}
			processed++
			if skip, reason := filter.SkipWork(work, filterOpts); skip {
				logger.Debug("skipping work", "id", work.ID, "reason", reason, "source", key)
				continue
			}
			if st.IsRejected(work.ID) {
				logger.Debug("skipping previously rejected work", "id", work.ID, "source", key)
				continue
			}
			if merge {
				if mergedExists(cfg.ImagesDir, work.ID) {
					logger.Debug("skipping merged work", "id", work.ID, "source", key)
					continue
				}
			}
			var names []string
			complete := true
			for _, img := range work.Pages {
				name, err := download.FileNameFor(work.Source, work.ID, img.Index, img.URL)
				if err != nil {
					logger.Warn("cannot derive file name", "id", work.ID, "error", err)
					complete = false
					continue
				}
				names = append(names, name)
				jobs = append(jobs, download.Job{
					URL:      img.URL,
					Filename: name,
					Source:   work.Source,
					IllustID: work.ID,
					Page:     img.Index,
					Title:    work.Title,
					Author:   work.Author,
					Tags:     work.Tags,
				})
			}
			if complete && len(names) > 1 {
				pageNames[work.ID] = names
			}
		}

		pageFailures := runJobs(ctx, d, jobs, cfg.Concurrency, logger, dryRun, st)
		if merge && !dryRun {
			mergeVariations(cfg, pageNames, logger)
		}
		failures += pageFailures
		if pageFailures > 0 {
			// Page barrier: not every job on this page finished, so the cursor does not advance.
			if !dryRun {
				_ = st.Save(cfg.StateDir)
			}
			return failures, nil
		}

		if page.NextCursor != "" {
			st.Cursors[key] = page.NextCursor
		} else {
			delete(st.Cursors, key)
		}
		if !dryRun {
			if err := st.Save(cfg.StateDir); err != nil {
				return failures, err
			}
		}

		if page.NextCursor == "" {
			break
		}
		if ctx.Err() != nil {
			break
		}
	}
	return failures, nil
}

// runJobs executes one page of download jobs concurrently and returns the
// failure count. Jobs rejected by content analysis are recorded in state and
// do not count as failures.
func runJobs(ctx context.Context, d *download.Downloader, jobs []download.Job, workers int, logger *slog.Logger, dryRun bool, st *state.State) int {
	if len(jobs) == 0 {
		return 0
	}
	if workers < 1 {
		workers = 1
	}

	ch := make(chan download.Job)
	var wg sync.WaitGroup
	var mu sync.Mutex
	failures := 0

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range ch {
				if dryRun {
					logger.Info("would download", "file", job.Filename, "source", job.Source)
					continue
				}
				status, err := d.Download(ctx, job)
				switch {
				case status == download.Rejected:
					mu.Lock()
					st.AddRejected(job.IllustID, 10000)
					mu.Unlock()
					logger.Info("rejected by content analysis", "file", job.Filename, "illust", job.IllustID, "reason", err)
				case err != nil || status == download.Failed:
					mu.Lock()
					failures++
					mu.Unlock()
					logger.Warn("download failed", "file", job.Filename, "url", job.URL, "error", err)
				default:
					logger.Debug("download result", "file", job.Filename, "status", status.String())
				}
			}
		}()
	}

	func() {
		defer close(ch)
		for _, job := range jobs {
			select {
			case ch <- job:
			case <-ctx.Done():
				return
			}
		}
	}()
	wg.Wait()
	return failures
}

// mergeVariations combines the downloaded pages of each work that look like
// variations of one picture (差分) into looping APNGs, then removes the pages
// it merged. Works whose pages failed, were rejected or do not resemble each
// other keep their page files untouched. A work may contain several variation
// sets and standalone pages; each set is merged on its own.
func mergeVariations(cfg *config.Config, works map[int64][]string, logger *slog.Logger) {
	delay := time.Duration(cfg.VariationDelayMS) * time.Millisecond
	for id, names := range works {
		if mergedExists(cfg.ImagesDir, id) {
			continue
		}
		paths := make([]string, 0, len(names))
		complete := true
		for _, name := range names {
			p := filepath.Join(cfg.ImagesDir, name)
			if _, err := os.Stat(p); err != nil {
				complete = false
				break
			}
			paths = append(paths, p)
		}
		if !complete {
			continue
		}
		opts := variation.Options{
			MinSimilarity:  cfg.VariationMinSimilarity,
			MatchCharacter: cfg.VariationCharacterMatch,
		}
		finals, err := variation.Merge(cfg.ImagesDir, id, paths, delay, opts)
		if err != nil {
			if errors.Is(err, variation.ErrNotVariation) {
				logger.Debug("pages are not variations; keeping them", "illust", id, "reason", err)
			} else {
				logger.Warn("cannot merge variations", "illust", id, "error", err)
			}
			continue
		}
		logger.Info("merged variations into APNG", "illust", id, "pages", len(paths), "files", finals)
	}
}

// mergedExists reports whether a previous run merged part of this work: the
// whole work into {id}.png, or, for a work with several variation sets, the
// first set into {id}_v1.png.
func mergedExists(dir string, id int64) bool {
	for _, name := range []string{fmt.Sprintf("%d.png", id), fmt.Sprintf("%d_v1.png", id)} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

func filterSources(all []config.Source, want []string) []config.Source {
	if len(want) == 0 {
		return all
	}
	set := make(map[string]struct{}, len(want))
	for _, w := range want {
		set[w] = struct{}{}
	}
	var out []config.Source
	for _, s := range all {
		if _, ok := set[s.Type]; ok {
			out = append(out, s)
		}
	}
	return out
}

func sourceKey(s config.Source) string {
	switch s.Type {
	case "bookmarks":
		return "bookmarks:" + s.Restrict
	case "search":
		return strings.Join([]string{"search", s.Tag, s.SearchTarget, s.Sort, s.Duration}, ":")
	case "lolicon", "konachan", "danbooru":
		// 用图源名 + 标签 + 评分 + 随机 + API 地址区分不同查询的游标：
		// 随机翻页不写游标，而镜像的页码互不通用，都不能共用同一个键。
		return strings.Join([]string{s.Type, strings.Join(s.Tags, "+"), s.Rating, s.APIBase, fmt.Sprintf("random=%t", s.Random)}, ":")
	default:
		return "recommended"
	}
}

// imageHostsFor 根据选中的图源推导允许下载的图片主机白名单。
// 自定义 api_base 的图源无法预知图片主机，此时回退为不限制主机。
func imageHostsFor(sources []config.Source) []string {
	set := make(map[string]struct{})
	add := func(h string) { set[h] = struct{}{} }
	relaxed := false
	for _, s := range sources {
		if s.APIBase != "" {
			// 自定义镜像的图片主机未知；不能只因它放弃其它图源的白名单，
			// 先标记为放宽，最后再回退为不限制主机（仍要求 https）。
			relaxed = true
		}
		switch s.Type {
		case "bookmarks", "search", "recommended":
			add("i.pximg.net")
		case "lolicon":
			// lolicon 返回 pixiv 原图 URL；经 proxy:"null" 直连 i.pximg.net。
			add("i.pximg.net")
		case "konachan":
			add("konachan.net")
			add("konachan.com")
		case "danbooru":
			add("danbooru.donmai.us")
			add("cdn.donmai.us")
		}
	}
	if relaxed {
		return nil
	}
	out := make([]string, 0, len(set))
	for h := range set {
		out = append(out, h)
	}
	return out
}

// isPixivType 报告该 source 类型是否属于需要 pixiv 登录的图源。
func isPixivType(t string) bool {
	switch t {
	case "bookmarks", "search", "recommended":
		return true
	}
	return false
}

// newSource 按 source 类型构造实际的图源适配器。
// pixiv 类型需要已登录的 client；其余图源只需 HTTP 客户端。
func newSource(src config.Source, client *pixiv.Client, httpClient *http.Client, userID int64, st *state.State, logger *slog.Logger) (source.Source, error) {
	if isPixivType(src.Type) {
		if client == nil {
			return nil, fmt.Errorf("pixiv source %q requires a logged-in client", src.Type)
		}
		ps := source.NewPixiv(client, src.Type, src, userID)
		ps.Viewed = func() []int64 { return st.RecentViewed(200) }
		ps.RecordViewed = func(id int64) { st.AddViewed(id, 500) }
		return ps, nil
	}
	return source.New(src, source.Options{
		Pixiv:  client,
		HTTP:   httpClient,
		Logger: logger,
	})
}

func newHTTPClient(proxy string) (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = 16
	if proxy != "" {
		u, err := url.Parse(proxy)
		if err != nil {
			return nil, fmt.Errorf("parse proxy URL: %w", err)
		}
		transport.Proxy = http.ProxyURL(u)
	} else {
		transport.Proxy = http.ProxyFromEnvironment
	}
	return &http.Client{Transport: transport, Timeout: 30 * time.Second}, nil
}

func newLogger(level string) *slog.Logger {
	var l slog.Level
	switch strings.ToLower(level) {
	case "debug":
		l = slog.LevelDebug
	case "warn":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	default:
		l = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: l}))
}

type multiFlag []string

func (m *multiFlag) String() string { return strings.Join(*m, ",") }

func (m *multiFlag) Set(v string) error {
	*m = append(*m, v)
	return nil
}
