package imagehub

import (
	"regexp"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

// 仅允许预定义的匿名事件名，避免任意输入污染统计表。
var validEventNames = map[string]bool{
	"page_view":        true,
	"cta_upload":       true,
	"mcp_doc_open":     true,
	"mcp_copy":         true,
	"email_code_sent":  true,
	"register_success": true,
	"login_success":    true,
	"upload_success":   true,
	"convert_success":  true,
}

// IsValidEventName 判断事件名是否在预定义白名单内。
func IsValidEventName(name string) bool { return validEventNames[strings.TrimSpace(name)] }

var clientEventNames = map[string]bool{
	"cta_upload":   true,
	"mcp_doc_open": true,
	"mcp_copy":     true,
}

// IsClientEventName 判断事件名是否允许由前端埋点上报。
func IsClientEventName(name string) bool { return clientEventNames[strings.TrimSpace(name)] }

// FunnelSteps 是推广转化漏斗的固定顺序。
var FunnelSteps = []string{
	"page_view",
	"cta_upload",
	"email_code_sent",
	"register_success",
	"upload_success",
}

// TrackEvent 是一次匿名访问或关键转化事件；所有字段都会经过净化，不承载个人信息。
type TrackEvent struct {
	VisitorID string
	Name      string
	Path      string
	Source    string
	Medium    string
	Campaign  string
	Lang      string
}

var analyticsDimRe = regexp.MustCompile(`[^a-zA-Z0-9._:/-]+`)
var analyticsVisitorRe = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

func clip(s string, max int) string {
	if len(s) > max {
		return s[:max]
	}
	return s
}

func cleanDim(s string, max int) string {
	s = analyticsDimRe.ReplaceAllString(strings.TrimSpace(s), "-")
	return clip(strings.Trim(s, "-"), max)
}

func sanitizeTrackEvent(e TrackEvent) (WebEvent, bool) {
	name := strings.TrimSpace(e.Name)
	if !validEventNames[name] {
		return WebEvent{}, false
	}
	visitor := analyticsVisitorRe.ReplaceAllString(strings.TrimSpace(e.VisitorID), "")
	if len(visitor) < 16 || len(visitor) > 64 {
		return WebEvent{}, false
	}
	p := strings.TrimSpace(e.Path)
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	if p == "" || !strings.HasPrefix(p, "/") {
		p = "/"
	}
	source := cleanDim(e.Source, 120)
	if source == "" {
		source = "direct"
	}
	lang := strings.ToLower(strings.TrimSpace(e.Lang))
	if lang != "en" {
		lang = "zh"
	}
	now := time.Now()
	return WebEvent{
		VisitorID: visitor,
		Name:      name,
		Path:      clip(p, 255),
		Source:    source,
		Medium:    cleanDim(e.Medium, 60),
		Campaign:  cleanDim(e.Campaign, 120),
		Lang:      lang,
		Day:       now.Format("2006-01-02"),
		CreatedAt: now,
	}, true
}

// analyticsTracker 以非阻塞方式批量写入匿名事件，队列满时丢弃，不影响主请求。
type analyticsTracker struct {
	db     *gorm.DB
	queue  chan WebEvent
	flushC chan chan struct{}
	stop   chan struct{}
	done   chan struct{}
	once   sync.Once
}

func newAnalyticsTracker(db *gorm.DB) *analyticsTracker {
	t := &analyticsTracker{
		db:     db,
		queue:  make(chan WebEvent, 1024),
		flushC: make(chan chan struct{}),
		stop:   make(chan struct{}),
		done:   make(chan struct{}),
	}
	go t.run()
	return t
}

func (t *analyticsTracker) run() {
	defer close(t.done)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	buf := make([]WebEvent, 0, 128)
	flush := func() {
		if len(buf) == 0 {
			return
		}
		_ = t.db.CreateInBatches(buf, 100).Error
		buf = buf[:0]
	}
	for {
		select {
		case e := <-t.queue:
			buf = append(buf, e)
			if len(buf) >= 128 {
				flush()
			}
		case <-ticker.C:
			flush()
		case ack := <-t.flushC:
			flush()
			close(ack)
		case <-t.stop:
			for {
				select {
				case e := <-t.queue:
					buf = append(buf, e)
				default:
					flush()
					return
				}
			}
		}
	}
}

func (t *analyticsTracker) Track(e TrackEvent) {
	if t == nil {
		return
	}
	ev, ok := sanitizeTrackEvent(e)
	if !ok {
		return
	}
	select {
	case t.queue <- ev:
	default:
	}
}

// Flush 等待当前队列中的事件写入数据库，主要供测试与优雅退出使用。
func (t *analyticsTracker) Flush() {
	if t == nil {
		return
	}
	ack := make(chan struct{})
	select {
	case t.flushC <- ack:
		<-ack
	case <-t.done:
	}
}

func (t *analyticsTracker) Close() {
	if t == nil {
		return
	}
	t.once.Do(func() {
		close(t.stop)
		<-t.done
	})
}

// Track 记录一条匿名事件（非关键路径，失败不影响业务）。
func (s *Service) Track(e TrackEvent) {
	s.analytics.Track(e)
}

// FlushAnalytics 将待写入的匿名事件立即落库。
func (s *Service) FlushAnalytics() {
	s.analytics.Flush()
}

// AnalyticsRow 是来源 / 页面 / 语言等维度的一行聚合结果。
type AnalyticsRow struct {
	Key      string `json:"key"`
	PV       int64  `json:"pv"`
	UV       int64  `json:"uv"`
	SharePct int    `json:"share_pct"`
}

// FunnelStep 是转化漏斗中的一步。
type FunnelStep struct {
	Name     string `json:"name"`
	Total    int64  `json:"total"`
	Visitors int64  `json:"visitors"`
	RatePct  int    `json:"rate_pct"`
}

// DailyRow 是单日访问汇总。
type DailyRow struct {
	Day      string `json:"day"`
	PV       int64  `json:"pv"`
	UV       int64  `json:"uv"`
	MaxCount int64  `json:"-"`
}

// AnalyticsSummary 是分析看板所需的全部聚合数据。
type AnalyticsSummary struct {
	Days        int
	PageViews   int64
	Visitors    int64
	NewVisitors int64
	Sources     []AnalyticsRow
	Pages       []AnalyticsRow
	Langs       []AnalyticsRow
	Funnel      []FunnelStep
	Daily       []DailyRow
	MaxDaily    int64
}

// AnalyticsSummary 统计最近 days 天（1~90）的匿名访问与转化数据。
func (s *Service) AnalyticsSummary(days int) (AnalyticsSummary, error) {
	if days < 1 || days > 90 {
		days = 30
	}
	cutoff := time.Now().AddDate(0, 0, -days)
	base := func() *gorm.DB {
		return s.db.Model(&WebEvent{}).Where("created_at >= ?", cutoff)
	}
	sum := AnalyticsSummary{Days: days}

	if err := base().Where("name = ?", "page_view").Count(&sum.PageViews).Error; err != nil {
		return sum, err
	}
	if err := base().Where("name = ?", "page_view").
		Select("COUNT(DISTINCT visitor_id)").Scan(&sum.Visitors).Error; err != nil {
		return sum, err
	}
	// 新访客：窗口内首次出现时间不早于窗口起点。
	var newVisitors int64
	if err := s.db.Raw(`SELECT COUNT(*) FROM (
		SELECT visitor_id FROM imghub_web_event WHERE created_at >= ?
		GROUP BY visitor_id HAVING MIN(created_at) >= ?
	)`, cutoff, cutoff).Scan(&newVisitors).Error; err != nil {
		return sum, err
	}
	sum.NewVisitors = newVisitors

	groupRows := func(col string, limit int) ([]AnalyticsRow, error) {
		var rows []AnalyticsRow
		err := base().Where("name = ?", "page_view").
			Select(col + " AS key, COUNT(*) AS pv, COUNT(DISTINCT visitor_id) AS uv").
			Group(col).Order("pv DESC").Limit(limit).Scan(&rows).Error
		for i := range rows {
			if sum.PageViews > 0 {
				rows[i].SharePct = int((rows[i].PV*100 + sum.PageViews/2) / sum.PageViews)
			}
		}
		return rows, err
	}
	var err error
	if sum.Sources, err = groupRows("source", 12); err != nil {
		return sum, err
	}
	if sum.Pages, err = groupRows("path", 12); err != nil {
		return sum, err
	}
	if sum.Langs, err = groupRows("lang", 4); err != nil {
		return sum, err
	}

	var funnelRows []FunnelStep
	if err := base().Where("name IN ?", FunnelSteps).
		Select("name, COUNT(*) AS total, COUNT(DISTINCT visitor_id) AS visitors").
		Group("name").Scan(&funnelRows).Error; err != nil {
		return sum, err
	}
	byName := make(map[string]FunnelStep, len(funnelRows))
	for _, r := range funnelRows {
		byName[r.Name] = r
	}
	var firstVisitors int64
	for _, step := range FunnelSteps {
		r := byName[step]
		r.Name = step
		if step == FunnelSteps[0] {
			firstVisitors = r.Visitors
		}
		if firstVisitors > 0 {
			r.RatePct = int((r.Visitors*100 + firstVisitors/2) / firstVisitors)
		}
		sum.Funnel = append(sum.Funnel, r)
	}

	if err := base().Where("name = ?", "page_view").
		Select("day, COUNT(*) AS pv, COUNT(DISTINCT visitor_id) AS uv").
		Group("day").Order("day ASC").Limit(90).Scan(&sum.Daily).Error; err != nil {
		return sum, err
	}
	for i := range sum.Daily {
		if sum.Daily[i].PV > sum.MaxDaily {
			sum.MaxDaily = sum.Daily[i].PV
		}
	}
	return sum, nil
}
