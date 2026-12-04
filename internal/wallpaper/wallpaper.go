// Package wallpaper 把竖向图片原地转成横向壁纸，避免桌面幻灯片在平铺时
// 只显示画面中心、或缩放时两侧留黑边。
//
// 宽高比 ≥ 目标比例（默认 16:9）的图不动；低于「细长阈值」（默认 0.8）
// 的图先按人脸位置裁出 4:3 条带，其余竖向图整图保留；主体缩放到目标
// 高度后居中，两侧用原图放大、模糊、压暗后的背景填充。
package wallpaper

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/MaikoTan/randamu/internal/face"
	"github.com/MaikoTan/randamu/internal/metadata"
	"github.com/MaikoTan/randamu/internal/webp"
)

// Options 配置一次转换。
type Options struct {
	// Width、Height 是输出分辨率，0 用默认值 1920x1080。
	Width, Height int
	// PortraitAspect 是细长阈值：宽高比低于它的图用「人脸裁 4:3 条带」，
	// 否则用「整图缩放」。0 用默认值 0.8。
	PortraitAspect float64
	// Face 是人脸检测器；nil 或未检出人脸时，细长图从顶部起裁。
	Face *face.Detector
	// JPEGQuality 是 JPEG 编码质量（1-100），0 用默认值 90。
	JPEGQuality int
	// Log 用于输出进度，可为 nil。
	Log *slog.Logger
}

// Transform 就地处理 path 指向的图片。图片已是横向时不做任何改动。
// 返回是否发生了改写。原图的格式（按扩展名）与内嵌元信息都会保留。
func Transform(path string, opts Options) (bool, error) {
	w, h := opts.Width, opts.Height
	if w <= 0 {
		w = 1920
	}
	if h <= 0 {
		h = 1080
	}
	pa := opts.PortraitAspect
	if pa <= 0 {
		pa = 0.8
	}
	q := opts.JPEGQuality
	if q <= 0 {
		q = 90
	}

	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".gif":
		// 可能是动图，跳过。
		return false, nil
	case ".jpg", ".jpeg", ".png", ".webp":
	default:
		return false, fmt.Errorf("wallpaper: unsupported format %q", ext)
	}

	// 先取出旧元信息，重新编码后再写回。
	info, _ := metadata.Detect(path)

	img, err := decode(path)
	if err != nil {
		return false, err
	}
	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if srcW < 2 || srcH < 2 {
		return false, nil
	}
	target := float64(w) / float64(h)
	if float64(srcW)/float64(srcH) >= target {
		// 已是横向或接近横向，交给幻灯片自己处理。
		return false, nil
	}

	// 主体：太细长的裁 4:3 条带，其余竖向图整图。
	var subject image.Image
	if float64(srcW)/float64(srcH) < pa {
		subject = cropPortrait(img, opts.Face, w, h)
	} else {
		subject = img
	}

	// 主体缩放到目标高度（宽度随之等比，必然窄于目标宽度）。
	sb := subject.Bounds()
	subW := sb.Dx() * h / sb.Dy()
	subject = resize(subject, subW, h)

	// 背景：原图放大铺满、模糊、压暗去饱和。
	bg := resize(img, w, h)
	bg = blur(bg, max(4, w/32))
	bg = darken(bg, 0.35, 0.45)

	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(out, out.Bounds(), bg, image.Point{}, draw.Src)
	ox := (w - subW) / 2
	draw.Draw(out, image.Rect(ox, 0, ox+subW, h), subject, subject.Bounds().Min, draw.Src)

	if err := writeEncoded(path, out, ext, q); err != nil {
		return false, err
	}
	// 元信息内嵌是尽力而为的，与下载器一致。
	if info.Source != "" {
		_ = metadata.Write(path, info)
	}
	if opts.Log != nil {
		opts.Log.Debug("portrait image converted to wallpaper", "file", path)
	}
	return true, nil
}

// cropPortrait 按人脸中心裁出 4:3 条带；人脸中心放在条带 40% 高度处，
// 保证头部有足够的头顶空间。未检出人脸时从距顶部 1/6 处起裁。
func cropPortrait(img image.Image, det *face.Detector, w, h int) image.Image {
	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	ch := srcW * 3 / 4
	if ch > srcH {
		ch = srcH
	}
	y0 := srcH / 6
	if det != nil {
		if faces := det.Detect(img, face.Options{MaxFaces: 1}); len(faces) > 0 {
			cy := faces[0].Y + faces[0].H/2
			y0 = cy - ch*2/5
		}
	}
	if y0 < 0 {
		y0 = 0
	}
	if y0+ch > srcH {
		y0 = srcH - ch
	}
	sub := image.NewNRGBA(image.Rect(0, 0, srcW, ch))
	draw.Draw(sub, sub.Bounds(), img, image.Pt(b.Min.X, b.Min.Y+y0), draw.Src)
	return sub
}

// decode 按文件扩展名解码 JPEG/PNG/WebP。
func decode(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	switch strings.ToLower(filepath.Ext(path)) {
	case ".webp":
		return webp.Decode(f)
	default:
		img, _, err := image.Decode(f)
		return img, err
	}
}

// writeEncoded 以原格式把图写回 path：先写临时文件再原子改名。
func writeEncoded(path string, img image.Image, ext string, quality int) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".wallpaper-*"+ext)
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		tmp.Close()
		os.Remove(tmpName)
	}
	switch ext {
	case ".webp":
		err = webp.Encode(tmp, img, 0)
	case ".png":
		err = png.Encode(tmp, img)
	default:
		err = jpeg.Encode(tmp, img, &jpeg.Options{Quality: quality})
	}
	if err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if st, statErr := os.Stat(path); statErr == nil {
		_ = os.Chmod(tmpName, st.Mode().Perm())
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}

// resize 用双线性插值把图缩放到 dstW*dstH。
func resize(src image.Image, dstW, dstH int) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	sb := src.Bounds()
	if dstW == sb.Dx() && dstH == sb.Dy() {
		draw.Draw(out, out.Bounds(), src, sb.Min, draw.Src)
		return out
	}
	sw, sh := float64(sb.Dx()), float64(sb.Dy())
	fw, fh := float64(dstW), float64(dstH)
	for y := 0; y < dstH; y++ {
		sy := (float64(y)+0.5)*sh/fh + float64(sb.Min.Y) - 0.5
		for x := 0; x < dstW; x++ {
			sx := (float64(x)+0.5)*sw/fw + float64(sb.Min.X) - 0.5
			out.SetNRGBA(x, y, bilinear(src, sx, sy))
		}
	}
	return out
}

// bilinear 在浮点坐标处取双线性插值颜色。
func bilinear(src image.Image, x, y float64) color.NRGBA {
	x0, y0 := int(x), int(y)
	if x < 0 {
		x0 = -1
	}
	if y < 0 {
		y0 = -1
	}
	dx, dy := x-float64(x0), y-float64(y0)
	c00 := color.NRGBAModel.Convert(src.At(x0, y0)).(color.NRGBA)
	c10 := color.NRGBAModel.Convert(src.At(x0+1, y0)).(color.NRGBA)
	c01 := color.NRGBAModel.Convert(src.At(x0, y0+1)).(color.NRGBA)
	c11 := color.NRGBAModel.Convert(src.At(x0+1, y0+1)).(color.NRGBA)
	lerp := func(a, b uint8, t float64) uint8 {
		return uint8(float64(a) + (float64(b)-float64(a))*t)
	}
	top := color.NRGBA{lerp(c00.R, c10.R, dx), lerp(c00.G, c10.G, dx), lerp(c00.B, c10.B, dx), lerp(c00.A, c10.A, dx)}
	bot := color.NRGBA{lerp(c01.R, c11.R, dx), lerp(c01.G, c11.G, dx), lerp(c01.B, c11.B, dx), lerp(c01.A, c11.A, dx)}
	return color.NRGBA{lerp(top.R, bot.R, dy), lerp(top.G, bot.G, dy), lerp(top.B, bot.B, dy), lerp(top.A, bot.A, dy)}
}

// blur 是两步盒式模糊（近似高斯），半径 r。
func blur(img *image.NRGBA, r int) *image.NRGBA {
	if r < 1 || img.Bounds().Dx() < 1 || img.Bounds().Dy() < 1 {
		return img
	}
	return boxBlurY(boxBlurX(img, r), r)
}

func boxBlurX(img *image.NRGBA, r int) *image.NRGBA {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	n := 2*r + 1
	for y := 0; y < h; y++ {
		var rs, gs, bs, as int64
		for x := -r; x <= r; x++ {
			p := img.NRGBAAt(clamp(x, 0, w-1), y)
			rs += int64(p.R)
			gs += int64(p.G)
			bs += int64(p.B)
			as += int64(p.A)
		}
		for x := 0; x < w; x++ {
			out.SetNRGBA(x, y, color.NRGBA{
				uint8(rs / int64(n)), uint8(gs / int64(n)), uint8(bs / int64(n)), uint8(as / int64(n)),
			})
			// 滑动窗口：去掉 x-r，加入 x+r+1。
			p := img.NRGBAAt(clamp(x-r, 0, w-1), y)
			rs -= int64(p.R)
			gs -= int64(p.G)
			bs -= int64(p.B)
			as -= int64(p.A)
			p = img.NRGBAAt(clamp(x+r+1, 0, w-1), y)
			rs += int64(p.R)
			gs += int64(p.G)
			bs += int64(p.B)
			as += int64(p.A)
		}
	}
	return out
}

func boxBlurY(img *image.NRGBA, r int) *image.NRGBA {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	n := 2*r + 1
	for x := 0; x < w; x++ {
		var rs, gs, bs, as int64
		for y := -r; y <= r; y++ {
			p := img.NRGBAAt(x, clamp(y, 0, h-1))
			rs += int64(p.R)
			gs += int64(p.G)
			bs += int64(p.B)
			as += int64(p.A)
		}
		for y := 0; y < h; y++ {
			out.SetNRGBA(x, y, color.NRGBA{
				uint8(rs / int64(n)), uint8(gs / int64(n)), uint8(bs / int64(n)), uint8(as / int64(n)),
			})
			p := img.NRGBAAt(x, clamp(y-r, 0, h-1))
			rs -= int64(p.R)
			gs -= int64(p.G)
			bs -= int64(p.B)
			as -= int64(p.A)
			p = img.NRGBAAt(x, clamp(y+r+1, 0, h-1))
			rs += int64(p.R)
			gs += int64(p.G)
			bs += int64(p.B)
			as += int64(p.A)
		}
	}
	return out
}

// darken 把图压暗并降低饱和度（sat 0..1 为保留的饱和度比例）。
func darken(img *image.NRGBA, scale, sat float64) *image.NRGBA {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			p := img.NRGBAAt(x, y)
			l := 0.299*float64(p.R) + 0.587*float64(p.G) + 0.114*float64(p.B)
			r := l + (float64(p.R)-l)*sat
			g := l + (float64(p.G)-l)*sat
			bb := l + (float64(p.B)-l)*sat
			out.SetNRGBA(x, y, color.NRGBA{
				uint8(r * scale), uint8(g * scale), uint8(bb * scale), p.A,
			})
		}
	}
	return out
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
