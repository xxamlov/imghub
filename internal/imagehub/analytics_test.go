package imagehub

import (
	"strings"
	"testing"
	"time"
)

func TestSanitizeTrackEvent(t *testing.T) {
	valid := "0123456789abcdef0123456789abcdef"
	cases := []struct {
		name  string
		in    TrackEvent
		want  bool
		check func(t *testing.T, e WebEvent)
	}{
		{
			name: "合法事件并净化维度",
			in: TrackEvent{
				VisitorID: valid, Name: "page_view", Path: "/?email=a@b.com",
				Source: "Google Search!", Medium: "cpc", Campaign: "spring 2026", Lang: "EN",
			},
			want: true,
			check: func(t *testing.T, e WebEvent) {
				if e.Path != "/" || e.Lang != "en" || e.Source != "Google-Search" || e.Campaign != "spring-2026" {
					t.Fatalf("净化结果异常: %+v", e)
				}
				if e.Day != time.Now().Format("2006-01-02") {
					t.Fatalf("日期异常: %s", e.Day)
				}
			},
		},
		{
			name: "空来源回落 direct",
			in:   TrackEvent{VisitorID: valid, Name: "upload_success", Path: "/app/upload"},
			want: true,
			check: func(t *testing.T, e WebEvent) {
				if e.Source != "direct" || e.Lang != "zh" {
					t.Fatalf("默认维度异常: %+v", e)
				}
			},
		},
		{
			name: "未授权事件名被丢弃",
			in:   TrackEvent{VisitorID: valid, Name: "drop_table", Path: "/"},
			want: false,
		},
		{
			name: "非法访客标识被丢弃",
			in:   TrackEvent{VisitorID: "admin@example.com", Name: "page_view", Path: "/"},
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := sanitizeTrackEvent(tc.in)
			if ok != tc.want {
				t.Fatalf("ok=%v, want=%v", ok, tc.want)
			}
			if ok && tc.check != nil {
				tc.check(t, got)
			}
		})
	}
	if !IsClientEventName("cta_upload") || IsClientEventName("page_view") || IsClientEventName("upload_success") {
		t.Fatal("前端埋点白名单错误")
	}
}

func TestAnalyticsSummaryAggregation(t *testing.T) {
	cfg := testServiceConfig(t)
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	// 模拟跨两日、多访客与多来源事件
	rows := []WebEvent{
		{VisitorID: "v1", Name: "page_view", Path: "/", Source: "google", Medium: "organic", Lang: "zh", Day: yesterday.Format("2006-01-02"), CreatedAt: yesterday},
		{VisitorID: "v1", Name: "cta_upload", Path: "/", Source: "google", Medium: "organic", Lang: "zh", Day: yesterday.Format("2006-01-02"), CreatedAt: yesterday},
		{VisitorID: "v2", Name: "page_view", Path: "/", Source: "reddit", Medium: "social", Lang: "en", Day: now.Format("2006-01-02"), CreatedAt: now},
		{VisitorID: "v2", Name: "register_success", Path: "/app/register", Source: "reddit", Medium: "social", Lang: "en", Day: now.Format("2006-01-02"), CreatedAt: now},
		{VisitorID: "v2", Name: "upload_success", Path: "/app/upload", Source: "reddit", Medium: "social", Lang: "en", Day: now.Format("2006-01-02"), CreatedAt: now},
	}
	if err := svc.db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	sum, err := svc.AnalyticsSummary(30)
	if err != nil {
		t.Fatal(err)
	}
	if sum.PageViews != 2 || sum.Visitors != 2 || sum.NewVisitors != 2 {
		t.Fatalf("概览统计异常: %+v", sum)
	}
	if len(sum.Daily) != 2 || sum.MaxDaily <= 0 {
		t.Fatalf("每日趋势异常: %+v, max=%d", sum.Daily, sum.MaxDaily)
	}
	if len(sum.Sources) != 2 || !strings.Contains(sum.Sources[0].Key, "google") && !strings.Contains(sum.Sources[0].Key, "reddit") {
		t.Fatalf("来源统计异常: %+v", sum.Sources)
	}
	if len(sum.Funnel) != len(FunnelSteps) {
		t.Fatalf("漏斗步数异常: %d", len(sum.Funnel))
	}
	if sum.Funnel[0].Visitors != 2 || sum.Funnel[4].Visitors != 1 || sum.Funnel[4].RatePct != 50 {
		t.Fatalf("漏斗转化异常: %+v", sum.Funnel)
	}
}
