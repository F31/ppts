package main

import (
	"testing"

	"github.com/F31/ppts/internal/project"
)

func TestSlideTypeBuckets(t *testing.T) {
	cases := []struct {
		name string
		page *project.Page
		want string
	}{
		{"table wins", &project.Page{Shapes: []*project.Shape{{Kind: "table", TableCells: [][]string{{"a"}}}}}, "table"},
		{"chart", &project.Page{Shapes: []*project.Shape{{Kind: "chart", ChartSeries: []project.ChartSeriesData{{Name: "s"}}}}}, "chart"},
		{"picture", &project.Page{Shapes: []*project.Shape{{Kind: "picture"}}}, "image"},
		{"opaque treated as image", &project.Page{Shapes: []*project.Shape{{Kind: "graphicFrame", Opaque: true}}}, "image"},
		{"notes only", &project.Page{NotesText: "备注"}, "notes"},
		{"plain text", &project.Page{Shapes: []*project.Shape{{Kind: "textBox", Text: "文字"}}}, "text"},
	}
	for _, c := range cases {
		if got := slideType(c.page); got != c.want {
			t.Errorf("%s: slideType=%q, want %q", c.name, got, c.want)
		}
	}
}

func TestSummarizeBucketsPassRateAndP95(t *testing.T) {
	pages := []pageResult{
		{SlideType: "table", OK: true, DurationS: 1.0},
		{SlideType: "table", OK: false, DurationS: 2.0},
		{SlideType: "table", Error: "boom", DurationS: 0.2},
		{SlideType: "image", OK: true, DurationS: 3.0},
	}
	buckets := summarizeBuckets(pages)
	table := buckets["table"]
	if table.Pages != 3 || table.PagesOK != 1 || table.PagesError != 1 {
		t.Fatalf("table bucket = %+v", table)
	}
	if table.PassRate != 0.5 {
		t.Fatalf("table pass rate = %v, want 0.5（错误页不计入分母）", table.PassRate)
	}
	if table.AvgSeconds != 1.5 {
		t.Fatalf("table avg = %v, want 1.5", table.AvgSeconds)
	}
	if image := buckets["image"]; image.Pages != 1 || image.PassRate != 1 || image.P95Seconds != 3 {
		t.Fatalf("image bucket = %+v", image)
	}
}

func TestParseDeckFilter(t *testing.T) {
	got := parseDeckFilter(" s113, s114 ,,")
	if len(got) != 2 || !got["s113"] || !got["s114"] {
		t.Fatalf("parseDeckFilter = %v", got)
	}
	if len(parseDeckFilter("")) != 0 {
		t.Fatalf("empty filter should be empty map")
	}
}
