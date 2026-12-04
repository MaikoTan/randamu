// Package face 用嵌入的 LBP 级联检测动漫图片中的人脸位置，供壁纸生成等
// 需要「知道人物在哪」的功能使用。
//
// 模型是 nagadomi 的 lbpcascade_animeface（MIT 许可，见文件头注释），
// 与 OpenCV 的 LBP 级联格式完全兼容：弱分类器为深度 1 的决策树，
// 每个特征是在 3x3 分块上的 LBP 码，用 256 位子集位图决定左右分支。
package face

import (
	_ "embed"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"sort"
	"strconv"
	"strings"
)

//go:embed lbpcascade_animeface.xml
var cascadeXML []byte

// Rect 是检测到的人脸矩形，坐标在传入图像的像素空间内。
type Rect struct {
	X, Y, W, H int
}

// rect 是特征块：宽高为块的尺寸，特征覆盖其 3x3 邻域。
type rect struct{ x, y, w, h int }

// stump 是深度 1 的 LBP 弱分类器：subset 的第 code 位为 1 时走 left 叶子。
type stump struct {
	feature int
	subset  [8]uint32
	left    float64
	right   float64
}

type stage struct {
	threshold float64
	stumps    []stump
}

// Detector 是动漫人脸检测器，线程安全。
type Detector struct {
	winW, winH int
	features   []rect
	stages     []stage
}

// Options 控制一次检测。
type Options struct {
	// MaxDimension 是检测时缩小到的最大边长，0 用默认值 600。
	// 缩小能大幅加快扫描，同时保持对小脸（约 24px 起）的召回。
	MaxDimension int
	// ScaleFactor 是每层金字塔的缩放比，0 用默认值 1.1。
	ScaleFactor float64
	// MinNeighbors 是保留一个人脸所需的最少重叠窗口数，0 用默认值 2。
	MinNeighbors int
	// MaxFaces 是返回的人脸数上限，0 用默认值 1（按分数取最强）。
	MaxFaces int
}

// New 解析嵌入的级联模型，构建检测器。
func New() (*Detector, error) {
	var doc xmlDoc
	if err := xml.Unmarshal(cascadeXML, &doc); err != nil {
		return nil, fmt.Errorf("face: parse cascade: %w", err)
	}
	c := doc.Cascade
	if c.FeatureType != "LBP" || c.Width == 0 || c.Height == 0 {
		return nil, errors.New("face: unsupported cascade (want 24x24 LBP)")
	}
	d := &Detector{winW: c.Width, winH: c.Height}
	for _, f := range c.Features.Features {
		v := strings.Fields(f.Rect)
		if len(v) != 4 {
			return nil, fmt.Errorf("face: bad feature rect %q", f.Rect)
		}
		nums := make([]int, 4)
		for i, s := range v {
			n, err := strconv.Atoi(s)
			if err != nil {
				return nil, fmt.Errorf("face: bad feature rect %q", f.Rect)
			}
			nums[i] = n
		}
		d.features = append(d.features, rect{nums[0], nums[1], nums[2], nums[3]})
	}
	for _, st := range c.Stages.Stages {
		sg := stage{threshold: st.Threshold}
		for _, w := range st.Weak.Weak {
			s, err := parseStump(w.InternalNodes, w.LeafValues)
			if err != nil {
				return nil, err
			}
			if s.feature < 0 || s.feature >= len(d.features) {
				return nil, fmt.Errorf("face: feature index %d out of range", s.feature)
			}
			sg.stumps = append(sg.stumps, s)
		}
		d.stages = append(d.stages, sg)
	}
	if len(d.stages) == 0 || len(d.features) == 0 {
		return nil, errors.New("face: cascade has no stages or features")
	}
	return d, nil
}

// xmlDoc 是对应级联文件结构的 xml 骨架。
type xmlDoc struct {
	Cascade xmlCascade `xml:"cascade"`
}

type xmlCascade struct {
	FeatureType string `xml:"featureType"`
	Width       int    `xml:"width"`
	Height      int    `xml:"height"`
	Stages      struct {
		Stages []xmlStage `xml:"_"`
	} `xml:"stages"`
	Features struct {
		Features []xmlFeature `xml:"_"`
	} `xml:"features"`
}

type xmlStage struct {
	Threshold float64 `xml:"stageThreshold"`
	Weak      struct {
		Weak []xmlWeak `xml:"_"`
	} `xml:"weakClassifiers"`
}

type xmlWeak struct {
	InternalNodes string `xml:"internalNodes"`
	LeafValues    string `xml:"leafValues"`
}

type xmlFeature struct {
	Rect string `xml:"rect"`
}

// parseStump 解析一个弱分类器：internalNodes 含
// left right featureIdx 加上 8 个 32 位子集位图，leafValues 是两个叶子值。
func parseStump(internal, leaves string) (stump, error) {
	fields := strings.Fields(internal)
	if len(fields) != 11 {
		return stump{}, fmt.Errorf("face: bad internalNodes (%d values)", len(fields))
	}
	vals := make([]int32, 11)
	for i, s := range fields {
		n, err := strconv.ParseInt(s, 10, 32)
		if err != nil {
			return stump{}, fmt.Errorf("face: bad internalNodes value %q", s)
		}
		vals[i] = int32(n)
	}
	lf := strings.Fields(leaves)
	if len(lf) != 2 {
		return stump{}, fmt.Errorf("face: bad leafValues %q", leaves)
	}
	left, err := strconv.ParseFloat(lf[0], 64)
	if err != nil {
		return stump{}, fmt.Errorf("face: bad leafValues %q", leaves)
	}
	right, err := strconv.ParseFloat(lf[1], 64)
	if err != nil {
		return stump{}, fmt.Errorf("face: bad leafValues %q", leaves)
	}
	s := stump{feature: int(vals[2]), left: left, right: right}
	for i := 0; i < 8; i++ {
		s.subset[i] = uint32(vals[3+i])
	}
	return s, nil
}

// Detect 在 img 上扫描人脸，按 Options 返回矩形。
func (d *Detector) Detect(img image.Image, opts Options) []Rect {
	maxDim := opts.MaxDimension
	if maxDim <= 0 {
		maxDim = 600
	}
	scaleFactor := opts.ScaleFactor
	if scaleFactor <= 1 {
		scaleFactor = 1.1
	}
	minNeighbors := opts.MinNeighbors
	if minNeighbors <= 0 {
		minNeighbors = 2
	}
	maxFaces := opts.MaxFaces
	if maxFaces <= 0 {
		maxFaces = 1
	}

	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if srcW <= 0 || srcH <= 0 {
		return nil
	}
	ratio := float64(maxDim) / float64(max(srcW, srcH))
	if ratio > 1 {
		ratio = 1
	}
	dw, dh := max(1, int(float64(srcW)*ratio)), max(1, int(float64(srcH)*ratio))
	ii := newIntegral(downsampleGray(img, dw, dh), dw, dh)

	var hits []hit
	maxScale := float64(min(dw, dh)) / float64(min(d.winW, d.winH))
	for s := 1.0; s <= maxScale; s *= scaleFactor {
		winW, winH := int(float64(d.winW)*s), int(float64(d.winH)*s)
		if winW > dw || winH > dh {
			break
		}
		step := int(s)
		if step < 1 {
			step = 1
		}
		for y := 0; y+winH <= dh; y += step {
			for x := 0; x+winW <= dw; x += step {
				if score, ok := d.evalWindow(ii, x, y, s); ok {
					hits = append(hits, hit{x, y, winW, winH, score})
				}
			}
		}
	}
	clusters := groupHits(hits, minNeighbors)

	// 取分数最高的 maxFaces 个，映射回原图坐标。
	sort.Slice(clusters, func(i, j int) bool {
		return clusters[i].score > clusters[j].score
	})
	if len(clusters) > maxFaces {
		clusters = clusters[:maxFaces]
	}
	out := make([]Rect, 0, len(clusters))
	for _, c := range clusters {
		out = append(out, Rect{
			X: b.Min.X + int(float64(c.x)/ratio),
			Y: b.Min.Y + int(float64(c.y)/ratio),
			W: max(1, int(float64(c.w)/ratio)),
			H: max(1, int(float64(c.h)/ratio)),
		})
	}
	return out
}

// evalWindow 评估窗口 (wx,wy)（尺寸 24*s）是否通过所有阶段。
func (d *Detector) evalWindow(ii *integral, wx, wy int, s float64) (float64, bool) {
	var last float64
	for _, sg := range d.stages {
		var st float64
		for _, sp := range sg.stumps {
			code := d.lbpCode(ii, wx, wy, s, d.features[sp.feature])
			if sp.subset[code>>5]&(uint32(1)<<uint(code&31)) != 0 {
				st += sp.left
			} else {
				st += sp.right
			}
		}
		if st < sg.threshold {
			return 0, false
		}
		last = st
	}
	return last, true
}

// lbpCode 计算特征块在窗口内 3x3 邻域的 LBP 码（0..255）。
// 8 个邻居与中心的比较结果按 128..1 的位权编码，与 OpenCV 一致。
func (d *Detector) lbpCode(ii *integral, wx, wy int, s float64, f rect) int {
	var sum [3][3]int64
	for row := 0; row < 3; row++ {
		y0 := wy + int(float64(f.y+row*f.h)*s)
		y1 := wy + int(float64(f.y+(row+1)*f.h)*s)
		for col := 0; col < 3; col++ {
			x0 := wx + int(float64(f.x+col*f.w)*s)
			x1 := wx + int(float64(f.x+(col+1)*f.w)*s)
			sum[row][col] = ii.rect(x0, y0, x1, y1)
		}
	}
	c := sum[1][1]
	code := 0
	if sum[0][0] >= c {
		code |= 128
	}
	if sum[0][1] >= c {
		code |= 64
	}
	if sum[0][2] >= c {
		code |= 32
	}
	if sum[1][2] >= c {
		code |= 16
	}
	if sum[2][2] >= c {
		code |= 8
	}
	if sum[2][1] >= c {
		code |= 4
	}
	if sum[2][0] >= c {
		code |= 2
	}
	if sum[1][0] >= c {
		code |= 1
	}
	return code
}

// groupHits 把重叠的候选窗口聚成脸，返回通过 minNeighbors 阈值的簇。
// 每个簇的框是成员按分数加权的平均，避免并集把框越撑越大。
type hit struct {
	x, y, w, h int
	score      float64
}

func groupHits(hits []hit, minNeighbors int) []hit {
	type cluster struct {
		x, y, w, h float64
		n          int
		score      float64
	}
	// 分数高的优先，保证强响应先占簇。
	sort.Slice(hits, func(i, j int) bool {
		return hits[i].score > hits[j].score
	})
	var clusters []*cluster
	for _, h := range hits {
		placed := false
		for _, c := range clusters {
			cx, cy := int(c.x), int(c.y)
			cw, chh := int(c.w), int(c.h)
			// 同一张脸在不同尺度上的窗口会互相重叠，但尺寸差异有限；
			// 并集合并会把框越撑越大，故限制只合并尺寸相近的窗口。
			if sizeRatio(cw, h.w) < 0.25 && iou(cx, cy, cw, chh, h.x, h.y, h.w, h.h) >= 0.3 {
				// 分数加权平均合并。
				c.n++
				w := h.score
				c.x = (c.x*c.score + float64(h.x)*w) / (c.score + w)
				c.y = (c.y*c.score + float64(h.y)*w) / (c.score + w)
				c.w = (c.w*c.score + float64(h.w)*w) / (c.score + w)
				c.h = (c.h*c.score + float64(h.h)*w) / (c.score + w)
				c.score += w
				placed = true
				break
			}
		}
		if !placed {
			clusters = append(clusters, &cluster{
				x: float64(h.x), y: float64(h.y),
				w: float64(h.w), h: float64(h.h),
				n: 1, score: h.score,
			})
		}
	}
	var out []hit
	for _, c := range clusters {
		if c.n >= minNeighbors {
			out = append(out, hit{
				x: int(c.x), y: int(c.y),
				w: int(c.w), h: int(c.h),
				score: c.score,
			})
		}
	}
	return out
}

// sizeRatio 是两个边长尺度之比的 log2 绝对值，<1 表示差异小于一倍。
func sizeRatio(a, b int) float64 {
	if a <= 0 || b <= 0 {
		return 1
	}
	// 用浮点比值的绝对值取对数，避免位运算边界。
	r := float64(max(a, b)) / float64(min(a, b))
	if r <= 1 {
		return 0
	}
	return math.Log2(r)
}

// iou 是两个矩形的交并比。
func iou(ax, ay, aw, ah, bx, by, bw, bh int) float64 {
	x0, y0 := max(ax, bx), max(ay, by)
	x1, y1 := min(ax+aw, bx+bw), min(ay+ah, by+bh)
	if x1 <= x0 || y1 <= y0 {
		return 0
	}
	inter := (x1 - x0) * (y1 - y0)
	union := aw*ah + bw*bh - inter
	if union <= 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

// integral 是整型积分图，rect 返回 [x0,y0,x1,y1) 区域的像素和。
type integral struct {
	w, h int
	s    []int64
}

func newIntegral(gray []uint8, w, h int) *integral {
	stride := w + 1
	s := make([]int64, (h+1)*stride)
	for y := 0; y < h; y++ {
		var row int64
		base := y * w
		for x := 0; x < w; x++ {
			row += int64(gray[base+x])
			s[(y+1)*stride+x+1] = s[y*stride+x+1] + row
		}
	}
	return &integral{w: w, h: h, s: s}
}

func (ii *integral) rect(x0, y0, x1, y1 int) int64 {
	stride := ii.w + 1
	return ii.s[y1*stride+x1] - ii.s[y0*stride+x1] - ii.s[y1*stride+x0] + ii.s[y0*stride+x0]
}

// downsampleGray 把 img 缩小到 dw*dh 并转成亮度灰度。
// 用区域中心点采样，保留 LBP 比较所需的局部对比度；盒式平均会把
// 边缘抹平，让某些脸在级联的分数上逼近阈值而漏检。
func downsampleGray(img image.Image, dw, dh int) []uint8 {
	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	out := make([]uint8, dw*dh)
	for y := 0; y < dh; y++ {
		sy := b.Min.Y + (2*y+1)*srcH/(2*dh)
		for x := 0; x < dw; x++ {
			sx := b.Min.X + (2*x+1)*srcW/(2*dw)
			out[y*dw+x] = luma(img.At(sx, sy))
		}
	}
	return out
}

// luma 按 BT.601 把像素转成 0..255 亮度。
func luma(c color.Color) uint8 {
	r, g, b, _ := c.RGBA()
	return uint8((299*(r>>8) + 587*(g>>8) + 114*(b>>8)) / 1000)
}
