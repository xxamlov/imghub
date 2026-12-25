package imagehub

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/HugoSmits86/nativewebp"
)

func decodeWebPConfig(b []byte) (image.Config, error) {
	return nativewebp.DecodeConfig(bytes.NewReader(b))
}

func realPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 2), G: uint8(y * 3), B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestApplyTransformConvertAndThumbnail(t *testing.T) {
	src := realPNG(t, 120, 80)
	cfg := TransformConfig{
		ConvertFormat:  "webp",
		ThumbEnabled:   true,
		ThumbMaxWidth:  48,
		ThumbMaxHeight: 48,
		ThumbFit:       "contain",
	}
	res, err := ApplyTransform(src, "png", cfg)
	if err != nil {
		t.Fatalf("ApplyTransform: %v", err)
	}
	if res.Ext != "webp" || string(res.Data[:4]) != "RIFF" || string(res.Data[8:12]) != "WEBP" {
		t.Fatalf("主文件未转换为 WebP: ext=%s", res.Ext)
	}
	if len(res.ThumbData) < 12 || string(res.ThumbData[:4]) != "RIFF" || string(res.ThumbData[8:12]) != "WEBP" {
		t.Fatal("缩略图未生成合法 WebP")
	}
	thumbCfg, err := decodeWebPConfig(res.ThumbData)
	if err != nil {
		t.Fatalf("解码 WebP 缩略图失败: %v", err)
	}
	if thumbCfg.Width != 48 || thumbCfg.Height != 32 {
		t.Fatalf("缩略图尺寸应受最大边 48p 限制且保持比例: %dx%d", thumbCfg.Width, thumbCfg.Height)
	}

	// JPG 转换
	res, err = ApplyTransform(src, "png", TransformConfig{ConvertFormat: "jpg"})
	if err != nil {
		t.Fatalf("JPG 转换: %v", err)
	}
	if res.Ext != "jpg" || res.Data[0] != 0xff || res.Data[1] != 0xd8 {
		t.Fatal("主文件未转换为 JPEG")
	}
	if _, err := jpeg.Decode(bytes.NewReader(res.Data)); err != nil {
		t.Fatalf("JPEG 解码失败: %v", err)
	}
}

func TestApplyTransformFitsAndPassthrough(t *testing.T) {
	src := realPNG(t, 120, 80)
	for _, fit := range []string{"contain", "cover", "fill"} {
		res, err := ApplyTransform(src, "png", TransformConfig{
			ThumbEnabled: true, ThumbMaxWidth: 60, ThumbMaxHeight: 40, ThumbFit: fit,
		})
		if err != nil {
			t.Fatalf("fit=%s: %v", fit, err)
		}
		cfg, err := decodeWebPConfig(res.ThumbData)
		if err != nil || cfg.Width != 60 || cfg.Height != 40 {
			t.Fatalf("fit=%s 缩略图尺寸异常: %+v err=%v", fit, cfg, err)
		}
	}
	// 非正方形上限：contain 保持比例不裁剪，cover / fill 填满上限
	big := realPNG(t, 120, 80)
	res, err := ApplyTransform(big, "png", TransformConfig{ThumbEnabled: true, ThumbMaxWidth: 64, ThumbMaxHeight: 64, ThumbFit: "contain"})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := decodeWebPConfig(res.ThumbData)
	if err != nil || cfg.Width != 64 || cfg.Height != 43 {
		t.Fatalf("contain 应等比缩放到 64×43 以内: %+v err=%v", cfg, err)
	}
	for _, fit := range []string{"cover", "fill"} {
		res, err = ApplyTransform(big, "png", TransformConfig{ThumbEnabled: true, ThumbMaxWidth: 64, ThumbMaxHeight: 64, ThumbFit: fit})
		if err != nil {
			t.Fatal(err)
		}
		cfg, err = decodeWebPConfig(res.ThumbData)
		if err != nil || cfg.Width != 64 || cfg.Height != 64 {
			t.Fatalf("fit=%s 应填满 64×64: %+v err=%v", fit, cfg, err)
		}
	}
	// 小图在 contain 下不应被放大或塞进大留白画布
	small := realPNG(t, 32, 24)
	res, err = ApplyTransform(small, "png", TransformConfig{ThumbEnabled: true, ThumbMaxWidth: 256, ThumbMaxHeight: 256, ThumbFit: "contain"})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = decodeWebPConfig(res.ThumbData)
	if err != nil || cfg.Width != 32 || cfg.Height != 24 {
		t.Fatalf("小图 contain 不应放大: %+v err=%v", cfg, err)
	}
	// 非图片文件原样透传
	raw := []byte("%PDF-1.7\nhello")
	res, err = ApplyTransform(raw, "pdf", TransformConfig{
		ConvertFormat: "webp", ThumbEnabled: true, ThumbMaxWidth: 64, ThumbMaxHeight: 64,
	})
	if err != nil || !bytes.Equal(res.Data, raw) || res.Ext != "pdf" || res.ThumbData != nil {
		t.Fatalf("非图片文件不应被转换: %+v err=%v", res, err)
	}
}

func TestApplyTransformVideoThumbnail(t *testing.T) {
	if !FFmpegAvailable() {
		t.Skip("未安装 ffmpeg，跳过视频缩略图测试")
	}
	bin := ffmpegBinary()
	videoPath := filepath.Join(t.TempDir(), "clip.mp4")
	cmd := exec.Command(bin, "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc=size=64x48:rate=1", "-t", "1",
		"-c:v", "mpeg4", "-pix_fmt", "yuv420p", "-f", "mp4", "-y", videoPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("生成测试视频失败: %v: %s", err, out)
	}
	data, err := os.ReadFile(videoPath)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ApplyTransform(data, "mp4", TransformConfig{
		ConvertFormat: "webp", ThumbEnabled: true,
		ThumbMaxWidth: 32, ThumbMaxHeight: 32, ThumbFit: "contain",
	})
	if err != nil {
		t.Fatalf("ApplyTransform 视频: %v", err)
	}
	if !bytes.Equal(res.Data, data) || res.Ext != "mp4" {
		t.Fatal("视频主文件应原样透传，不做格式转换")
	}
	if len(res.ThumbData) < 12 || string(res.ThumbData[:4]) != "RIFF" || string(res.ThumbData[8:12]) != "WEBP" {
		t.Fatal("视频未生成合法 WebP 首帧缩略图")
	}
	cfg, err := decodeWebPConfig(res.ThumbData)
	if err != nil || cfg.Width != 32 || cfg.Height != 24 {
		t.Fatalf("视频缩略图尺寸应受 32p 限制且保持比例: %+v err=%v", cfg, err)
	}
	if !IsSupportedVideoExt("webm") || !IsSupportedVideoExt(".MOV") || IsSupportedVideoExt("pdf") {
		t.Fatal("视频扩展名识别异常")
	}
}

func TestTransformConfigPersistenceAndConcurrency(t *testing.T) {
	ginSet, err := NewService(testServiceConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ginSet.Close() })
	if _, err := ginSet.CreateSystemUser(CreateUserArgs{Username: "alice", Password: "secret"}); err != nil {
		t.Fatal(err)
	}
	u, err := ginSet.AuthenticateUser("alice", "secret")
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithUserID(context.Background(), u.ID)
	want := TransformConfig{
		ConvertFormat: "jpg", ThumbEnabled: true,
		ThumbMaxWidth: 320, ThumbMaxHeight: 200, ThumbFit: "cover",
	}
	if err := ginSet.SetTransformConfig(ctx, want); err != nil {
		t.Fatalf("SetTransformConfig: %v", err)
	}
	if got := ginSet.TransformConfigForContext(ctx); got != want {
		t.Fatalf("配置未持久化: got %+v want %+v", got, want)
	}
	if err := ginSet.SetConvertConcurrency(8); err != nil {
		t.Fatalf("SetConvertConcurrency: %v", err)
	}
	if got := ginSet.ConvertConcurrency(); got != 8 || cap(ginSet.transformSem) != 8 {
		t.Fatalf("并发设置未生效: got=%d sem=%d", got, cap(ginSet.transformSem))
	}
	if err := ginSet.SetConvertConcurrency(0); err == nil {
		t.Fatal("并发数 0 应被拒绝")
	}
}

// moov 位于文件尾部的 MP4 必须能被视频首帧提取正确处理（stdin 管道不可 seek 会失败）。
func TestApplyTransformVideoWithMoovAtEnd(t *testing.T) {
	if !FFmpegAvailable() {
		t.Skip("未安装 ffmpeg，跳过视频缩略图测试")
	}
	videoPath := filepath.Join(t.TempDir(), "tail_moov.mp4")
	cmd := exec.Command(ffmpegBinary(), "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc2=size=640x480:rate=25", "-t", "2",
		"-c:v", "libx264", "-preset", "ultrafast", "-crf", "18",
		"-pix_fmt", "yuv420p", "-f", "mp4", "-y", videoPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("生成测试视频失败: %v: %s", err, out)
	}
	data, err := os.ReadFile(videoPath)
	if err != nil {
		t.Fatal(err)
	}
	// 确认 moov 在文件尾部（非 faststart），正是导致 pipe:0 失败的真实场景
	if bytes.Contains(data[:min(len(data), 4096)], []byte("moov")) {
		t.Fatal("测试视频应为 moov 在尾部的 MP4")
	}
	res, err := ApplyTransform(data, ".mp4", TransformConfig{
		ThumbEnabled: true, ThumbMaxWidth: 256, ThumbMaxHeight: 256, ThumbFit: "contain",
	})
	if err != nil {
		t.Fatalf("ApplyTransform: %v", err)
	}
	if res.ThumbErr != nil {
		t.Fatalf("视频首帧提取失败: %v", res.ThumbErr)
	}
	if len(res.ThumbData) < 12 || string(res.ThumbData[:4]) != "RIFF" || string(res.ThumbData[8:12]) != "WEBP" {
		t.Fatal("moov 在尾部的 MP4 未生成合法 WebP 缩略图")
	}
}

// 无损 WebP 缩略图不应比原图更大：高细节 JPEG 应自动缩小画布重编码
func TestApplyTransformThumbnailNeverLargerThanSource(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1200, 900))
	state := uint32(0x12345678)
	for y := 0; y < 900; y++ {
		for x := 0; x < 1200; x++ {
			state = state*1664525 + 1013904223
			v := uint8(state >> 24)
			img.Set(x, y, color.RGBA{R: v, G: uint8(v >> 1), B: uint8((x + y) & 0xff), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 88}); err != nil {
		t.Fatal(err)
	}
	src := buf.Bytes()
	if len(src) < 16*1024 {
		t.Fatalf("测试原图应大于 16KB，实际 %d", len(src))
	}
	res, err := ApplyTransform(src, ".jpg", TransformConfig{
		ThumbEnabled: true, ThumbMaxWidth: 640, ThumbMaxHeight: 640, ThumbFit: "contain",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("原图 %d B，缩略图 %d B", len(src), len(res.ThumbData))
	if len(res.ThumbData) >= len(src) {
		t.Fatalf("缩略图不应比原图大: thumb=%d src=%d", len(res.ThumbData), len(src))
	}
	cfg, err := decodeWebPConfig(res.ThumbData)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width > 640 || cfg.Height > 640 {
		t.Fatalf("缩略图尺寸超出上限: %dx%d", cfg.Width, cfg.Height)
	}
}
