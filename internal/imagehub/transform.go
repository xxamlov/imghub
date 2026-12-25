package imagehub

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"math"
	"strings"

	"github.com/HugoSmits86/nativewebp"
	_ "golang.org/x/image/bmp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// TransformConfig 是单个系统账号的上传转换与缩略图配置。
type TransformConfig struct {
	ConvertFormat  string // "", "webp", "jpg"
	ThumbEnabled   bool
	ThumbMaxWidth  int
	ThumbMaxHeight int
	ThumbFit       string // contain / cover / fill
}

// DefaultTransformConfig 返回默认配置：不转换、不生成缩略图。
func DefaultTransformConfig() TransformConfig {
	return TransformConfig{
		ThumbMaxWidth:  640,
		ThumbMaxHeight: 640,
		ThumbFit:       "contain",
	}
}

// normalize 清理并约束配置边界。
func (c TransformConfig) normalize() TransformConfig {
	switch strings.ToLower(strings.TrimSpace(c.ConvertFormat)) {
	case "webp", "jpg":
		c.ConvertFormat = strings.ToLower(strings.TrimSpace(c.ConvertFormat))
	default:
		c.ConvertFormat = ""
	}
	switch strings.ToLower(strings.TrimSpace(c.ThumbFit)) {
	case "cover", "fill":
		c.ThumbFit = strings.ToLower(strings.TrimSpace(c.ThumbFit))
	default:
		c.ThumbFit = "contain"
	}
	if c.ThumbMaxWidth <= 0 {
		c.ThumbMaxWidth = 640
	}
	if c.ThumbMaxHeight <= 0 {
		c.ThumbMaxHeight = 640
	}
	c.ThumbMaxWidth = clampInt(c.ThumbMaxWidth, 16, 4096)
	c.ThumbMaxHeight = clampInt(c.ThumbMaxHeight, 16, 4096)
	return c
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// TransformResult 是转换后的主文件与可选 WebP 缩略图。
type TransformResult struct {
	Data      []byte // 主文件字节（不转换时与输入一致）
	Ext       string // 主文件扩展名
	Mime      string // 主文件 MIME
	ThumbData []byte // 可选 WebP 缩略图字节，nil 表示不生成
	ThumbErr  error  // 缩略图生成失败原因（不阻断主文件上传）
}

// ApplyTransform 按账号配置执行图片格式转换与 WebP 缩略图生成。
// 视频仅提取首帧生成缩略图（主文件原样透传）；其余非图片文件直接原样透传。
func ApplyTransform(data []byte, ext string, cfg TransformConfig) (TransformResult, error) {
	out := TransformResult{Data: data, Ext: ext, Mime: mimeTypeByExt(ext)}
	cfg = cfg.normalize()
	if !cfg.ThumbEnabled && (cfg.ConvertFormat == "" || !IsSupportedImageExt(ext)) {
		return out, nil
	}

	// 视频：首帧生成 WebP 缩略图，主文件不做格式转换
	if IsSupportedVideoExt(ext) {
		if !cfg.ThumbEnabled {
			return out, nil
		}
		frame, err := videoFirstFrame(data, ext)
		if err != nil {
			// 解码失败或环境未安装 ffmpeg 时不阻断上传，但保留失败原因供记录
			out.ThumbErr = err
			return out, nil
		}
		thumb, err := encodeWebPThumbnail(frame, cfg, len(data))
		if err != nil {
			return TransformResult{}, err
		}
		out.ThumbData = thumb
		return out, nil
	}

	if !IsSupportedImageExt(ext) {
		return out, nil
	}

	src, err := decodeImageBytes(data)
	if err != nil {
		// 仅声明为图片但内容损坏时原样上传，避免阻断非图片文件
		return out, nil
	}

	if cfg.ConvertFormat != "" {
		encoded, newExt, err := encodeImage(src, cfg.ConvertFormat)
		if err != nil {
			return TransformResult{}, fmt.Errorf("图片格式转换失败: %w", err)
		}
		out.Data, out.Ext, out.Mime = encoded, newExt, mimeTypeByExt(newExt)
	}

	if cfg.ThumbEnabled {
		thumb, err := encodeWebPThumbnail(src, cfg, len(data))
		if err != nil {
			return TransformResult{}, err
		}
		out.ThumbData = thumb
	}
	return out, nil
}

// encodeWebPThumbnail 生成 WebP 缩略图。nativewebp 为无损 VP8L 编码，
// 对 16KB 以上原图施加体积上限（不超过原图的 70% 且不超过 96KB），
// 超限时逐级缩小画布重编码，仍不满足则放弃缩略图，避免缩略图比原图更大。
func encodeWebPThumbnail(src image.Image, cfg TransformConfig, originalSize int) ([]byte, error) {
	thumb := resizeThumbnail(src, cfg.ThumbMaxWidth, cfg.ThumbMaxHeight, cfg.ThumbFit)
	budget := 96 * 1024
	checkSize := originalSize >= 16*1024
	if checkSize {
		budget = min(budget, originalSize*7/10)
	}
	var best []byte
	for i := 0; i < 6; i++ {
		var buf bytes.Buffer
		if err := nativewebp.Encode(&buf, thumb, &nativewebp.Options{}); err != nil {
			return nil, fmt.Errorf("生成 WebP 缩略图失败: %w", err)
		}
		data := buf.Bytes()
		if best == nil || len(data) < len(best) {
			best = data
		}
		if !checkSize || len(data) <= budget {
			return data, nil
		}
		b := thumb.Bounds()
		w, h := b.Dx(), b.Dy()
		nw, nh := max(64, w*3/4), max(64, h*3/4)
		if nw == w && nh == h {
			break
		}
		thumb = scaleImageRGBA(thumb, nw, nh)
	}
	if checkSize && len(best) >= originalSize {
		return nil, nil
	}
	return best, nil
}

func scaleImageRGBA(src *image.RGBA, maxW, maxH int) *image.RGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	scale := math.Min(float64(maxW)/float64(sw), float64(maxH)/float64(sh))
	if scale >= 1 {
		return src
	}
	rw := max(1, int(math.Round(float64(sw)*scale)))
	rh := max(1, int(math.Round(float64(sh)*scale)))
	dst := image.NewRGBA(image.Rect(0, 0, rw, rh))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	return dst
}

func decodeImageBytes(data []byte) (image.Image, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	return img, err
}

func encodeImage(img image.Image, format string) ([]byte, string, error) {
	var buf bytes.Buffer
	switch format {
	case "webp":
		if err := nativewebp.Encode(&buf, img, &nativewebp.Options{}); err != nil {
			return nil, "", err
		}
		return buf.Bytes(), "webp", nil
	case "jpg":
		// JPEG 不支持透明通道，先铺白底再绘制
		b := img.Bounds()
		flat := image.NewRGBA(b)
		draw.Draw(flat, b, &image.Uniform{C: color.White}, image.Point{}, draw.Src)
		draw.Draw(flat, b, img, b.Min, draw.Over)
		if err := jpeg.Encode(&buf, flat, &jpeg.Options{Quality: 85}); err != nil {
			return nil, "", err
		}
		return buf.Bytes(), "jpg", nil
	default:
		return nil, "", fmt.Errorf("不支持的转换格式: %s", format)
	}
}

// resizeThumbnail 按最大宽高上限与填充模式生成缩略图。
// contain：等比缩放并完整保留，不超过上限、不放大、不裁剪、不补空白画布；
// cover：等比缩放并居中裁剪，填满上限尺寸；fill：直接拉伸填满上限尺寸。
func resizeThumbnail(src image.Image, maxW, maxH int, fit string) *image.RGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	if fit == "fill" {
		dst := image.NewRGBA(image.Rect(0, 0, maxW, maxH))
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, sb, draw.Over, nil)
		return dst
	}

	scale := math.Min(float64(maxW)/float64(sw), float64(maxH)/float64(sh))
	if fit == "cover" {
		scale = math.Max(float64(maxW)/float64(sw), float64(maxH)/float64(sh))
	} else if scale > 1 {
		// 上限约束：contain 不放大小图，避免小图被塞进大画布产生大片留白
		scale = 1
	}
	rw := int(math.Max(1, math.Round(float64(sw)*scale)))
	rh := int(math.Max(1, math.Round(float64(sh)*scale)))
	resized := image.NewRGBA(image.Rect(0, 0, rw, rh))
	if rw == sw && rh == sh {
		draw.Draw(resized, resized.Bounds(), src, sb.Min, draw.Src)
	} else {
		xdraw.CatmullRom.Scale(resized, resized.Bounds(), src, sb, draw.Over, nil)
	}
	if fit == "contain" {
		return resized
	}

	dst := image.NewRGBA(image.Rect(0, 0, maxW, maxH))
	offset := image.Pt((maxW-rw)/2, (maxH-rh)/2)
	draw.Draw(dst, image.Rect(offset.X, offset.Y, offset.X+rw, offset.Y+rh), resized, image.Point{}, draw.Over)
	return dst
}
