package imagehub

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"mime"
	"path"
	"strings"
	"unicode"
)

// UploadImageArgs 是 MCP 工具 upload_image 的入参结构。
type UploadImageArgs struct {
	// ImageBase64 为文件原始字节的 Base64，允许带 data:...;base64, 前缀。
	ImageBase64 string `json:"image_base64" jsonschema:"required,description=Base64-encoded file bytes; data URI prefix is accepted"`
	// Path 为可选的仓库内子目录，留空直接写入仓库根目录。
	Path string `json:"path,omitempty" jsonschema:"description=Optional subdirectory in the repository; omit for root"`
	// Filename 为可选的原始文件名；提供时保留文件名（净化后），同名同内容去重、同名不同内容覆盖。
	Filename string `json:"filename,omitempty" jsonschema:"description=Optional original file name; omit to use a content-derived name"`
	// 目标仓库定位：可指定数据库 ID 或 owner/repo；均留空则使用当前激活仓库。
	AccountID    uint   `json:"account_id,omitempty" jsonschema:"description=Optional account ID"`
	RepositoryID uint   `json:"repository_id,omitempty" jsonschema:"description=Optional registered repository ID"`
	Owner        string `json:"owner,omitempty" jsonschema:"description=Optional repository owner"`
	Repo         string `json:"repo,omitempty" jsonschema:"description=Optional repository name"`
	Branch       string `json:"branch,omitempty" jsonschema:"description=Optional branch; defaults to the repository default branch"`
	Proxy        string `json:"proxy,omitempty" jsonschema:"description=Optional proxy URL for this request"`
}

// DecodedImage 是解码并识别格式后的文件（图片或任意其它格式）。
type DecodedImage struct {
	Data    []byte
	Ext     string // 已知图片由 magic bytes 推断；其余按文件名扩展名或 bin
	Mime    string
	SHA256  string // 内容哈希，作为默认文件名或本地索引
	BlobSHA string // Git blob SHA1，用于与 GitHub 现有对象比对去重
	Name    string // 可选：调用方提供的原始文件名（需经 SanitizeFileName 净化）
}

// DecodeImage 解码 Base64（含 data URI），与 DecodeFile 等价但未传原始文件名。
func DecodeImage(input string, maxBytes int64) (DecodedImage, error) {
	return DecodeFile(input, "", maxBytes)
}

// DecodeFile 解码 Base64（含 data URI）并识别文件格式，支持任意文件类型。
//
// 图片等已知格式优先按 magic bytes 推断扩展名，避免后缀伪装；
// 其余格式（PDF/ZIP/文本/音视频等）回退到原始文件名扩展名，无法识别时使用 bin。
func DecodeFile(input, filename string, maxBytes int64) (DecodedImage, error) {
	var out DecodedImage
	raw := strings.TrimSpace(input)
	if raw == "" {
		return out, fmt.Errorf("image_base64 不能为空")
	}

	if strings.HasPrefix(raw, "data:") {
		comma := strings.IndexByte(raw, ',')
		if comma < 0 || !strings.Contains(raw[:comma], ";base64") {
			return out, fmt.Errorf("data URI 格式错误，需包含 ;base64,")
		}
		raw = raw[comma+1:]
	}

	// 允许 Base64 中的换行/空格（常见剪贴板、PEM 风格换行）。
	cleaned := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, raw)
	if cleaned == "" {
		return out, fmt.Errorf("image_base64 解码后为空")
	}

	// 先按编码长度估算，避免解码超大输入时分配过多内存。
	encodedLimit := (maxBytes + 2) / 3 * 4
	if int64(len(cleaned)) > encodedLimit+4 {
		return out, fmt.Errorf("文件超过大小上限 %d MB", maxBytes>>20)
	}

	data, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil {
		data, err = base64.RawStdEncoding.DecodeString(cleaned)
		if err != nil {
			return out, fmt.Errorf("image_base64 不是合法的 Base64: %w", err)
		}
	}
	if len(data) == 0 {
		return out, fmt.Errorf("文件内容为空")
	}
	if int64(len(data)) > maxBytes {
		return out, fmt.Errorf("文件大小 %d 字节超过上限 %d 字节", len(data), maxBytes)
	}

	ext, mime := detectFileType(data, filename)
	sum := sha256.Sum256(data)
	return DecodedImage{
		Data:    data,
		Ext:     ext,
		Mime:    mime,
		SHA256:  hex.EncodeToString(sum[:]),
		BlobSHA: gitBlobSHA(data),
		Name:    filename,
	}, nil
}

// detectFileType 优先按 magic bytes 识别已知图片与常见二进制格式，
// 其余按原始文件名的扩展名推断，最终回退到 bin / application/octet-stream。
func detectFileType(data []byte, filename string) (ext, mimeType string) {
	if ext, mimeType = detectImageType(data); ext != "" {
		return ext, mimeType
	}
	switch {
	case len(data) >= 4 && string(data[:4]) == "%PDF":
		return "pdf", "application/pdf"
	case len(data) >= 4 && string(data[:4]) == "PK\x03\x04":
		return "zip", "application/zip"
	case len(data) >= 3 && data[0] == 0x1f && data[1] == 0x8b && data[2] == 0x08:
		return "gz", "application/gzip"
	case len(data) >= 8 && string(data[4:8]) == "ftyp":
		return "mp4", "video/mp4"
	case len(data) >= 4 && string(data[:4]) == "OggS":
		return "ogg", "application/ogg"
	case len(data) >= 4 && string(data[:4]) == "RIFF" && len(data) >= 12 && string(data[8:12]) == "WAVE":
		return "wav", "audio/wav"
	case len(data) >= 4 && string(data[:4]) == "\x00asm":
		return "wasm", "application/wasm"
	}
	base := path.Base(strings.TrimSpace(filename))
	if dot := strings.LastIndexByte(base, '.'); dot >= 0 {
		tail := strings.ToLower(base[dot+1:])
		if len(tail) >= 1 && len(tail) <= 10 && isASCIIAlnum(tail) {
			return tail, mimeTypeByExt(tail)
		}
	}
	return "bin", "application/octet-stream"
}

func mimeTypeByExt(ext string) string {
	if m := mime.TypeByExtension("." + ext); m != "" {
		if i := strings.IndexByte(m, ';'); i >= 0 {
			return strings.TrimSpace(m[:i])
		}
		return m
	}
	return "application/octet-stream"
}

// IsSupportedImageExt 判断扩展名是否属于可解码的栅格图片（可做格式转换与缩略图）。
func IsSupportedImageExt(ext string) bool {
	switch strings.ToLower(strings.TrimPrefix(ext, ".")) {
	case "png", "jpg", "jpeg", "gif", "webp", "bmp":
		return true
	}
	return false
}

// gitBlobSHA 计算 Git blob 对象 SHA1：sha1("blob <len>\0" + data)。
// 与 GitHub Contents API 返回的 sha 字段一致，可用于零写入去重。
func gitBlobSHA(data []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(data))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

func detectImageType(b []byte) (ext, mime string) {
	switch {
	case len(b) >= 8 && string(b[:8]) == "\x89PNG\r\n\x1a\n":
		return "png", "image/png"
	case len(b) >= 3 && b[0] == 0xff && b[1] == 0xd8 && b[2] == 0xff:
		return "jpg", "image/jpeg"
	case len(b) >= 6 && (string(b[:6]) == "GIF87a" || string(b[:6]) == "GIF89a"):
		return "gif", "image/gif"
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "webp", "image/webp"
	case len(b) >= 2 && b[0] == 'B' && b[1] == 'M':
		return "bmp", "image/bmp"
	case len(b) >= 12 && string(b[4:8]) == "ftyp" &&
		(string(b[8:12]) == "avif" || string(b[8:12]) == "avis"):
		return "avif", "image/avif"
	case len(b) >= 4 && b[0] == 0x00 && b[1] == 0x00 && b[2] == 0x01 && b[3] == 0x00:
		return "ico", "image/x-icon"
	default:
		return "", ""
	}
}

// SanitizePrefix 规范化仓库目录前缀，阻止路径穿越与非法字符。
func SanitizePrefix(prefix string) (string, error) {
	prefix = strings.TrimSpace(prefix)
	prefix = strings.Trim(prefix, "/")
	if prefix == "" {
		return "", nil
	}
	segments := strings.Split(prefix, "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("目录前缀包含非法路径段: %q", prefix)
		}
		for _, r := range seg {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
				(r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.') {
				return "", fmt.Errorf("目录前缀只允许字母、数字、-、_、. 和 /: %q", prefix)
			}
		}
	}
	return strings.Join(segments, "/"), nil
}

// BuildObjectPath 生成内容寻址的仓库路径：<prefix>/<sha256>.<ext>。
func BuildObjectPath(prefix, sha256Hex, ext string) (string, error) {
	clean, err := SanitizePrefix(prefix)
	if err != nil {
		return "", err
	}
	name := sha256Hex + "." + ext
	if clean == "" {
		return name, nil
	}
	return clean + "/" + name, nil
}

// SanitizeFileName 净化原始文件名，返回 <stem>.<ext>；无法得到有效主文件名时返回空串。
// 扩展名始终以 magic bytes 识别结果为准，避免后缀伪装；保留中文等 Unicode 字符，
// 但剔除路径分隔符、控制字符与文件系统危险字符，防止路径穿越和非法仓库路径。
func SanitizeFileName(raw, ext string) string {
	name := strings.TrimSpace(raw)
	// 兼容浏览器上传的 C:\fakepath\foo.png 与 Unix 路径
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return ""
	}

	// 去掉原扩展名（仅当最后一段是 1~10 位 ASCII 字母数字），随后统一补上识别出的 ext
	if dot := strings.LastIndexByte(name, '.'); dot >= 0 {
		tail := name[dot+1:]
		if len(tail) >= 1 && len(tail) <= 10 && isASCIIAlnum(tail) {
			name = name[:dot]
		}
	}

	var b strings.Builder
	for _, r := range name {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r):
			b.WriteRune(r)
		case r == '-' || r == '_' || r == '.' || r == ' ' || r == '(' || r == ')' || r == '[' || r == ']' || r == '+' || r == ',' || r == '~':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	stem := strings.Trim(b.String(), " ._")
	if stem == "" || strings.EqualFold(stem, ".gitkeep") {
		return ""
	}
	runes := []rune(stem)
	if len(runes) > 120 {
		stem = strings.TrimRight(string(runes[:120]), " ._")
	}
	if stem == "" {
		return ""
	}
	return stem + "." + ext
}

func isASCIIAlnum(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

// BuildNamedObjectPath 生成保留原始文件名的仓库路径：<prefix>/<sanitized-name>.<ext>。
// 若原始文件名无法净化出有效名称，返回空串，由调用方回退到 SHA-256 命名。
func BuildNamedObjectPath(prefix, rawName, ext string) (string, error) {
	clean, err := SanitizePrefix(prefix)
	if err != nil {
		return "", err
	}
	name := SanitizeFileName(rawName, ext)
	if name == "" {
		return "", nil
	}
	if clean == "" {
		return name, nil
	}
	return clean + "/" + name, nil
}
