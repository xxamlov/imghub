package imagehub

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// LoadDotEnv 从工作目录向上（最多 5 级）查找 .env 并载入环境变量。
// 已存在的环境变量优先，不会被 .env 覆盖；未找到 .env 时返回空路径且不报错。
// 这样在 cmd/img-hub 目录执行 go run . 也能自动读取项目根目录的 .env。
func LoadDotEnv() (string, error) {
	dir, err := os.Getwd()
	if err == nil {
		for i := 0; i < 5; i++ {
			p := filepath.Join(dir, ".env")
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p, loadDotEnvFile(p)
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	// 补充查找可执行文件所在目录（兼容从任意目录启动编译产物）
	if exe, err := os.Executable(); err == nil {
		for _, base := range []string{filepath.Dir(exe), filepath.Dir(filepath.Dir(exe))} {
			if base == "" {
				continue
			}
			p := filepath.Join(base, ".env")
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p, loadDotEnvFile(p)
			}
		}
	}
	return "", nil
}

func loadDotEnvFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		if key == "" || !isEnvKey(key) {
			continue
		}
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		} else if pos := strings.Index(val, " #"); pos >= 0 {
			val = strings.TrimSpace(val[:pos])
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		_ = os.Setenv(key, val)
	}
	return scanner.Err()
}

func isEnvKey(s string) bool {
	for i, r := range s {
		if r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (i > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}
