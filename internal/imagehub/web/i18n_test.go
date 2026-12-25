package web_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var han = regexp.MustCompile(`[\p{Han}]`)

func englishDict(t *testing.T) map[string]string {
	t.Helper()
	b, err := os.ReadFile("i18n.json")
	if err != nil {
		t.Fatal(err)
	}
	var dict struct {
		EN map[string]string `json:"en"`
	}
	if err := json.Unmarshal(b, &dict); err != nil {
		t.Fatal(err)
	}
	for k, v := range dict.EN {
		if v == "" {
			t.Fatalf("英文词条 %q 为空", k)
		}
	}
	return dict.EN
}

// 模板中除语言切换按钮本身外，不允许出现未走翻译函数的硬编码中文。
func TestWebTemplatesNoHardcodedChinese(t *testing.T) {
	files, err := filepath.Glob("templates/*.html")
	if err != nil || len(files) == 0 {
		t.Fatalf("未找到模板: %v", err)
	}
	langBtn := regexp.MustCompile(`(?s)<a\s+class="lang-btn[^>]*>.*?</a>`)
	comment := regexp.MustCompile(`(?s)<!--.*?-->`)
	action := regexp.MustCompile(`\{\{.*?\}\}`)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		clean := comment.ReplaceAllString(string(b), "")
		clean = langBtn.ReplaceAllString(clean, "")
		clean = action.ReplaceAllString(clean, "")
		for i, line := range strings.Split(clean, "\n") {
			if han.MatchString(line) {
				t.Errorf("%s:%d 存在未翻译的中文: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
}

// 模板、Go 与 JS 中用于翻译的中文键必须全部在英文词典中，防止新增文案忘记英文。
func TestWebAllTranslationKeysHaveEnglish(t *testing.T) {
	en := englishDict(t)
	trKey := regexp.MustCompile(`\{\{call\s+[\w$.]*Tr\s+"([^"\\]+)"`)
	goTrKey := regexp.MustCompile(`\btr\("([^"\\]+)"`)
	jsTrKey := regexp.MustCompile(`\bt\('([^'\\]+)'`)

	check := func(src, name string, re *regexp.Regexp) {
		for _, m := range re.FindAllStringSubmatch(src, -1) {
			key := m[1]
			if !han.MatchString(key) {
				continue
			}
			if _, ok := en[key]; !ok {
				t.Errorf("%s 缺少英文词条: %q", name, key)
			}
		}
	}
	files, _ := filepath.Glob("templates/*.html")
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		check(string(b), f, trKey)
	}
	for _, f := range []string{"web.go", "static/app.js"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(f, ".js") {
			check(string(b), f, jsTrKey)
		} else {
			check(string(b), f, goTrKey)
		}
	}
	// CDN 镜像的名称与描述通过动态键翻译，逐项确认词典覆盖。
	for _, k := range []string{"国内快", "官方节点", "jsDelivr 官方"} {
		if _, ok := en[k]; !ok {
			t.Errorf("CDN 镜像缺少英文词条: %q", k)
		}
	}
}

// 设置弹窗内的所有输入控件必须带 name，否则 htmx 的 hx-include 收集不到值，保存按钮会提交空表单。
func TestWebSettingsInputsHaveNames(t *testing.T) {
	b, err := os.ReadFile("templates/layout.html")
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(b), `id="settings-modal"`)
	end := strings.Index(string(b), `id="modal-account"`)
	if start < 0 || end <= start {
		t.Fatal("未找到设置弹窗区域")
	}
	modal := string(b)[start:end]
	inputRe := regexp.MustCompile(`<input\b[^>]*>`)
	inputs := inputRe.FindAllString(modal, -1)
	if len(inputs) < 8 {
		t.Fatalf("设置弹窗输入控件数量异常: %d", len(inputs))
	}
	for _, tag := range inputs {
		if !regexp.MustCompile(`\bname="[^"]+"`).MatchString(tag) {
			t.Errorf("设置弹窗输入控件缺少 name 属性: %s", tag)
		}
	}
}
