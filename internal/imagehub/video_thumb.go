package imagehub

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"os"
	"os/exec"
	"strings"
	"time"
)

// IsSupportedVideoExt 判断扩展名是否属于可提取首帧生成缩略图的常见视频格式。
func IsSupportedVideoExt(ext string) bool {
	switch strings.ToLower(strings.TrimPrefix(ext, ".")) {
	case "mp4", "m4v", "mov", "webm", "mkv", "avi", "flv", "wmv", "mpeg", "mpg", "3gp", "ogv", "ts":
		return true
	}
	return false
}

// ffmpegBinary 返回可用的 ffmpeg 路径；支持 IMG_HUB_FFMPEG 覆盖，未安装时返回空串。
func ffmpegBinary() string {
	if v := strings.TrimSpace(os.Getenv("IMG_HUB_FFMPEG")); v != "" {
		return v
	}
	p, err := exec.LookPath("ffmpeg")
	if err != nil {
		return ""
	}
	return p
}

// FFmpegAvailable 报告当前环境是否具备视频首帧提取能力。
func FFmpegAvailable() bool {
	return ffmpegBinary() != ""
}

// videoFirstFrame 使用 ffmpeg 从视频首帧解码出 PNG 图像，供统一缩略图缩放与 WebP 编码使用。
// 必须写入临时文件再让 ffmpeg 读取：多数 MP4/MOV 的 moov 元数据位于文件尾部，
// 通过 stdin 管道输入时 ffmpeg 无法 seek 回读，会报 partial file / Invalid data。
func videoFirstFrame(data []byte, ext string) (image.Image, error) {
	bin := ffmpegBinary()
	if bin == "" {
		return nil, fmt.Errorf("未找到 ffmpeg（可用 IMG_HUB_FFMPEG 指定路径），无法生成视频缩略图")
	}
	suffix := sanitizeVideoSuffix(ext)
	tmp, err := os.CreateTemp("", "imghub-video-*"+suffix)
	if err != nil {
		return nil, fmt.Errorf("创建视频临时文件失败: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return nil, fmt.Errorf("写入视频临时文件失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("关闭视频临时文件失败: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin,
		"-hide_banner", "-loglevel", "error", "-an",
		"-i", tmpName, "-frames:v", "1",
		"-f", "image2pipe", "-vcodec", "png", "pipe:1")
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg != "" {
			return nil, fmt.Errorf("ffmpeg 提取视频首帧失败: %v: %s", err, msg)
		}
		return nil, fmt.Errorf("ffmpeg 提取视频首帧失败: %w", err)
	}
	if out.Len() == 0 {
		return nil, fmt.Errorf("视频未解码出有效帧")
	}
	img, _, err := image.Decode(bytes.NewReader(out.Bytes()))
	if err != nil {
		return nil, fmt.Errorf("解码视频首帧失败: %w", err)
	}
	return img, nil
}

func sanitizeVideoSuffix(ext string) string {
	s := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	var b strings.Builder
	for i, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if i >= 8 {
				break
			}
			b.WriteRune(r)
		} else {
			break
		}
	}
	if b.Len() == 0 {
		return ".mp4"
	}
	return "." + b.String()
}
