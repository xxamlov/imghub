package imagehub

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
)

func samplePNG() []byte {
	return append([]byte("\x89PNG\r\n\x1a\n"), []byte("fake-png-payload-for-unit-test")...)
}

func samplePNG2() []byte {
	return append([]byte("\x89PNG\r\n\x1a\n"), []byte("another-fake-png-payload-for-unit-test")...)
}

func TestDecodeImage(t *testing.T) {
	png := samplePNG()
	encoded := base64.StdEncoding.EncodeToString(png)

	img, err := DecodeImage("data:image/png;base64,"+encoded[:10]+"\n"+encoded[10:], 1<<20)
	if err != nil {
		t.Fatalf("DecodeImage: %v", err)
	}
	if img.Ext != "png" || img.Mime != "image/png" {
		t.Fatalf("识别结果错误: ext=%s mime=%s", img.Ext, img.Mime)
	}
	sum := sha256.Sum256(png)
	if img.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("sha256 不匹配: %s", img.SHA256)
	}
	if img.BlobSHA != gitBlobSHA(png) {
		t.Fatalf("blob sha1 不匹配: %s", img.BlobSHA)
	}

	cases := []struct {
		name    string
		data    []byte
		wantExt string
	}{
		{"jpeg", []byte("\xff\xd8\xff\xe0\x00\x10JFIF"), "jpg"},
		{"gif", []byte("GIF89a\x01\x00\x01\x00"), "gif"},
		{"webp", []byte("RIFF\x00\x00\x00\x00WEBPVP8 "), "webp"},
		{"bmp", []byte("BM\x00\x00\x00\x00"), "bmp"},
		{"avif", []byte("\x00\x00\x00\x1cftypavif\x00\x00\x00\x00"), "avif"},
		{"ico", []byte("\x00\x00\x01\x00\x01\x00"), "ico"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			img, err := DecodeImage(base64.StdEncoding.EncodeToString(tc.data), 1<<20)
			if err != nil || img.Ext != tc.wantExt {
				t.Fatalf("got ext=%s err=%v, want %s", img.Ext, err, tc.wantExt)
			}
		})
	}
}

func TestDecodeImageRejectsInvalid(t *testing.T) {
	cases := []struct {
		name  string
		input string
		max   int64
	}{
		{"empty", "", 1 << 20},
		{"bad base64", "!!!not-base64!!!", 1 << 20},
		{"bad data uri", "data:image/png,aaaa", 1 << 20},
		{"empty content", base64.StdEncoding.EncodeToString(nil), 1 << 20},
		{"too large", base64.StdEncoding.EncodeToString(samplePNG()), 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := DecodeImage(tc.input, tc.max); err == nil {
				t.Fatal("期望返回错误，实际成功")
			}
		})
	}
}

func TestDecodeFileAcceptsArbitraryFormats(t *testing.T) {
	cases := []struct {
		name     string
		filename string
		data     []byte
		wantExt  string
		wantMime string
	}{
		{"pdf magic", "doc.pdf", []byte("%PDF-1.7\nhello"), "pdf", "application/pdf"},
		{"zip magic", "bundle.zip", []byte("PK\x03\x04rest"), "zip", "application/zip"},
		{"text by name", "notes.txt", []byte("hello world"), "txt", "text/plain; charset=utf-8"},
		{"unknown ext", "blob", []byte("hello world"), "bin", "application/octet-stream"},
		{"short magic", "x", []byte("PK\x03"), "bin", "application/octet-stream"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecodeFile(base64.StdEncoding.EncodeToString(tc.data), tc.filename, 1<<20)
			if err != nil {
				t.Fatalf("DecodeFile: %v", err)
			}
			if got.Ext != tc.wantExt || !strings.HasPrefix(got.Mime, strings.Split(tc.wantMime, ";")[0]) {
				t.Fatalf("got ext=%s mime=%s, want ext=%s mime=%s", got.Ext, got.Mime, tc.wantExt, tc.wantMime)
			}
			if got.Name != tc.filename {
				t.Fatalf("原始文件名未保留: %q", got.Name)
			}
		})
	}
}

func TestGitBlobSHAEmptyBlob(t *testing.T) {
	img, err := DecodeImage(base64.StdEncoding.EncodeToString(nil), 1)
	_ = img
	if err == nil {
		t.Fatal("空内容应被拒绝")
	}
	// sha1("blob 0\x00") 是 Git 空 blob 的知名固定值。
	if got := gitBlobSHA([]byte{}); got != "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391" {
		t.Fatalf("git blob sha 不匹配: %s", got)
	}
}

func TestBuildObjectPath(t *testing.T) {
	p, err := BuildObjectPath("/blog/2026//", strings.Repeat("a", 64), "png")
	if err != nil || p != "blog/2026/"+strings.Repeat("a", 64)+".png" {
		t.Fatalf("got %q err=%v", p, err)
	}
	for _, bad := range []string{"../etc", "a/../b", "a b", "a\\b"} {
		if _, err := SanitizePrefix(bad); err == nil {
			t.Fatalf("前缀 %q 应被拒绝", bad)
		}
	}
}

func TestSanitizeFileName(t *testing.T) {
	cases := []struct{ raw, want string }{
		{"photo.png", "photo.png"},
		{"生成屌丝主题人物卡片-(4)_rmbg_20260831_151901.PNG", "生成屌丝主题人物卡片-(4)_rmbg_20260831_151901.png"},
		{`C:\fakepath\blog\my photo (1).jpg`, "my photo (1).png"},
		{"../etc/passwd.png", "passwd.png"},
		{"a:b*c?d<e>f|g\"h.png", "a_b_c_d_e_f_g_h.png"},
		{".gitkeep", ""},
		{"...", ""},
		{"v1.2.3.tar.gz.png", "v1.2.3.tar.gz.png"},
	}
	for _, tc := range cases {
		if got := SanitizeFileName(tc.raw, "png"); got != tc.want {
			t.Errorf("SanitizeFileName(%q, png) = %q, want %q", tc.raw, got, tc.want)
		}
	}
	if got := SanitizeFileName("photo.png", "jpg"); got != "photo.jpg" {
		t.Fatalf("扩展名应以 magic bytes 为准: %q", got)
	}
	p, err := BuildNamedObjectPath("/blog/2026//", "我的图 (1).png", "png")
	if err != nil || p != "blog/2026/我的图 (1).png" {
		t.Fatalf("BuildNamedObjectPath got %q err=%v", p, err)
	}
	if p, err := BuildNamedObjectPath("", ".gitkeep", "png"); err != nil || p != "" {
		t.Fatalf("无效文件名应回退到哈希命名: got %q err=%v", p, err)
	}
}
