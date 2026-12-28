// 讲稿生成：整稿上下文与页面洞察辅助。
//
// 把整份 PPT 的大纲、当前页位置和前后页标题交给写作模型，避免每页孤立生成、
// 开场/收尾缺位、跨页重复或断裂。这里的函数都是纯函数（只依赖解析后的页面列表），
// 便于单测锁定提示词内容。

package app

import (
	"fmt"
	"strings"
)

// pageTitle 取本页标题：优先 title 形状，缺省退回首个非空形状文字，再退回页码。
func pageTitle(pg parsedPage, index int) string {
	for _, sh := range pg.Shapes {
		if strings.Contains(strings.ToLower(strings.TrimSpace(sh.Kind)), "title") {
			if text := singleLineText(sh.Text); text != "" {
				return text
			}
		}
	}
	for _, sh := range pg.Shapes {
		if text := singleLineText(sh.Text); text != "" {
			return text
		}
	}
	if index >= 0 {
		return fmt.Sprintf("第 %d 页", index+1)
	}
	return "未命名页"
}

// singleLineText 把标题压成单行并限长，避免多行正文/长段落占据上下文预算。
func singleLineText(raw string) string {
	text := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if text == "" {
		return ""
	}
	runes := []rune(text)
	const maxTitleRunes = 28
	if len(runes) > maxTitleRunes {
		return string(runes[:maxTitleRunes]) + "…"
	}
	return text
}

// buildDeckContext 生成整稿上下文提示：全篇页数与标题大纲（≤30 页时全列，否则只给邻页）、
// 当前页位置，以及上一页/下一页的承接提示。页数不足 2 页或找不到当前页时返回空串。
func buildDeckContext(pages []parsedPage, slideID string) string {
	current := -1
	for i, pg := range pages {
		if pg.SlideID == slideID {
			current = i
			break
		}
	}
	if current < 0 || len(pages) <= 1 {
		return ""
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("【整稿上下文】全篇共 %d 页。", len(pages)))
	const outlineLimit = 30
	if len(pages) <= outlineLimit {
		b.WriteString("页面大纲：")
		for i, pg := range pages {
			if i > 0 {
				b.WriteString("；")
			}
			title := pageTitle(pg, i)
			if i == current {
				b.WriteString(fmt.Sprintf("【当前第%d页：%s】", i+1, title))
			} else {
				b.WriteString(fmt.Sprintf("%d %s", i+1, title))
			}
		}
		b.WriteString("。")
	} else {
		b.WriteString(fmt.Sprintf("当前为第 %d 页。", current+1))
	}
	if current > 0 {
		b.WriteString(fmt.Sprintf("上一页是《%s》，必要时承接它的结论；", pageTitle(pages[current-1], current-1)))
	} else {
		b.WriteString("本页是开篇，负责定调与交代主线；")
	}
	if current+1 < len(pages) {
		b.WriteString(fmt.Sprintf("下一页是《%s》，结尾可为它留一句自然过渡。", pageTitle(pages[current+1], current+1)))
	} else {
		b.WriteString("本页是收尾，负责收束全篇并给出行动方向。")
	}
	return b.String()
}
