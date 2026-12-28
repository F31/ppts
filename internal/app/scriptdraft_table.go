// 讲稿生成：表格结构化事实与派生洞察。
//
// 与 scriptdraft_facts.go 拆开：表格解析/统计规则较独立且持续演进，
// 单独成文件便于维护与测试；对外只暴露 tableStatFacts（供分析器注册表调用）。

package app

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// tableCellNum 是表格数据区一个可解析数值及其所在行（保留行下标用于维度名）。
type tableCellNum struct {
	row    int
	value  float64
	suffix string // "%" 等，用于展示与派生指标语义判断
}

// parseTableNumber 解析表格单元格里的数值：支持千分位、前后空格、货币符号、百分号、
// 括号负数；"—"/"NA" 等占位符视为无数值。返回值不含单位后缀（suffix 单独返回），
// 避免把 "%" 当成数字的一部分参与统计。
func parseTableNumber(raw string) (value float64, suffix string, ok bool) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "-" || s == "—" || s == "–" || strings.EqualFold(s, "NA") || strings.EqualFold(s, "N/A") {
		return 0, "", false
	}
	neg := false
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		neg = true
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	if strings.HasSuffix(s, "%") {
		suffix = "%"
		s = strings.TrimSpace(strings.TrimSuffix(s, "%"))
	}
	s = strings.TrimLeft(s, "¥￥$")
	s = strings.ReplaceAll(s, ",", "")
	s = strings.ReplaceAll(s, " ", "")
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, "", false
	}
	if neg {
		v = -v
	}
	return v, suffix, true
}

// tableColumnData 汇总一列数据区的数值、统一后缀与数据行下标（跳过合计/总计行）。
func tableColumnData(cells [][]string, dataRows []int, col int) (nums []tableCellNum, suffix string) {
	for _, r := range dataRows {
		v, s, ok := parseTableNumber(cellAt(cells, r, col))
		if !ok {
			continue
		}
		nums = append(nums, tableCellNum{row: r, value: v, suffix: s})
	}
	if len(nums) == 0 {
		return nil, ""
	}
	suffix = nums[0].suffix
	for _, n := range nums[1:] {
		if n.suffix != suffix {
			suffix = ""
			break
		}
	}
	return nums, suffix
}

// isIndexLikeHeader 判断表头是否只是序号/编号/排名列。
func isIndexLikeHeader(header string) bool {
	h := strings.ToLower(strings.TrimSpace(header))
	for _, key := range []string{"序号", "编号", "排名", "顺序", "no.", "no", "id", "#"} {
		if strings.Contains(h, key) {
			return true
		}
	}
	return false
}

// isIndexLikeColumn 判断一列是否只是序号/编号/排名（或按 1,2,3… 递增的行号）：
// 这类列的极值与占比没有业务含义，不应成为主指标或被讲成"最大/最小"。
func isIndexLikeColumn(header string, nums []tableCellNum) bool {
	if isIndexLikeHeader(header) {
		return true
	}
	if len(nums) < 2 {
		return false
	}
	consecutive := true
	for i, n := range nums {
		if n.value != float64(i+1) {
			consecutive = false
			break
		}
	}
	return consecutive
}

// isRateLikeHeader 判断表头是否表示比率/变化率：这类列做合计或"占比"没有业务含义。
func isRateLikeHeader(header string) bool {
	h := strings.ToLower(strings.TrimSpace(header))
	for _, key := range []string{"占比", "比例", "百分比", "份额", "同比", "环比", "增长率", "增速", "增幅", "降幅", "转化率", "率"} {
		if strings.Contains(h, key) {
			return true
		}
	}
	return false
}

// tableDataRowIndexes 返回去掉表头与合计/总计行后的数据行下标。
// 合计行若参与极值统计，会让「最大」永远是合计本身，讲稿结论失真，故跳过。
func tableDataRowIndexes(cells [][]string) []int {
	rows := len(cells)
	if rows < 2 {
		return nil
	}
	out := make([]int, 0, rows-1)
	for r := 1; r < rows; r++ {
		first := strings.ToLower(strings.TrimSpace(cellAt(cells, r, 0)))
		if strings.Contains(first, "合计") || strings.Contains(first, "总计") || strings.Contains(first, "小计") ||
			strings.Contains(first, "汇总") || strings.HasPrefix(first, "total") {
			continue
		}
		out = append(out, r)
	}
	return out
}

// fmtPercent1 用一位小数格式化百分比（去尾零），派生指标与模型抄写都按这个精确写法校验。
func fmtPercent1(v float64) string {
	rounded := math.Round(v*10) / 10
	return fmtFactNumber(rounded) + "%"
}

// tableStatFacts 从表格单元格提取确定性事实：
//   - 全列范围（table_stat）与极值对应维度（table_rank）：保持既有可追溯性；
//   - 派生洞察（table_total / table_share / table_change）：合计与均值、最高占比、首末变化，
//     全部由代码计算，避免模型凭空估算。
//
// 事实分级：仅主指标列（第一个数值列）的极值排名为 must_cover，其余均为 may_cite——
// 让讲稿"挑重点讲"而不必逐格念表；模型若引用其他数字，校验器仍保证与表内一致。
func tableStatFacts(slideID string, sh parsedShape) []draftFact {
	cells := sh.TableCells
	if len(cells) == 0 {
		return nil
	}
	cols := 0
	for _, r := range cells {
		if len(r) > cols {
			cols = len(r)
		}
	}
	if cols == 0 {
		return nil
	}
	headers := make([]string, cols)
	for c := 0; c < cols; c++ {
		headers[c] = strings.TrimSpace(cellAt(cells, 0, c))
	}
	dataRows := tableDataRowIndexes(cells)
	if len(dataRows) == 0 {
		return nil
	}
	// 维度列（排名/占比/变化里的行名）：第一个非索引、非纯数值的文本列；缺省退回第 0 列。
	dimCol := -1
	for c := 0; c < cols; c++ {
		if isIndexLikeHeader(headers[c]) {
			continue
		}
		nums, _ := tableColumnData(cells, dataRows, c)
		if len(nums) == 0 {
			dimCol = c
			break
		}
	}
	if dimCol < 0 {
		dimCol = 0
	}
	colLabel := func(c int) string {
		if headers[c] != "" {
			return headers[c]
		}
		return fmt.Sprintf("第 %d 列", c+1) // 无表头时以列号兜底（说明性文本）
	}

	type colInfo struct {
		col    int
		nums   []tableCellNum
		suffix string
	}
	infos := make([]colInfo, 0, cols)
	for c := 0; c < cols; c++ {
		nums, suffix := tableColumnData(cells, dataRows, c)
		if len(nums) == 0 {
			continue
		}
		if isIndexLikeColumn(headers[c], nums) {
			continue
		}
		infos = append(infos, colInfo{col: c, nums: nums, suffix: suffix})
	}
	if len(infos) == 0 {
		return nil
	}
	// 主指标列：优先首个有 >=2 个数值的列（可比较），否则首个数值列。
	primaryIdx := 0
	for i, info := range infos {
		if len(info.nums) >= 2 {
			primaryIdx = i
			break
		}
	}

	var out []draftFact
	makeFact := func(kind, value, requirement string) {
		out = append(out, draftFact{
			SlideID:     slideID,
			ShapeID:     strings.TrimSpace(sh.ID),
			ElementKind: "table",
			Kind:        kind,
			Value:       value,
			Confidence:  1.0,
			Source:      "structural",
			Requirement: requirement,
		})
	}

	// 第一遍：每列的范围与排名（排名需维度列存在且至少 2 个数值）。
	rankIdxByCol := map[int]int{}
	statIdxByCol := map[int]int{}
	for _, info := range infos {
		c := info.col
		label := colLabel(c)
		minN, maxN := info.nums[0], info.nums[0]
		for _, n := range info.nums[1:] {
			if n.value < minN.value {
				minN = n
			}
			if n.value > maxN.value {
				maxN = n
			}
		}
		statIdxByCol[c] = len(out)
		makeFact("table_stat",
			fmt.Sprintf("表格列「%s」数值范围：最小 %s，最大 %s", label,
				fmtFactNumber(minN.value)+info.suffix, fmtFactNumber(maxN.value)+info.suffix),
			factRequirementMay)
		if len(info.nums) < 2 || cols < 2 {
			continue
		}
		maxDim := strings.TrimSpace(cellAt(cells, maxN.row, dimCol))
		minDim := strings.TrimSpace(cellAt(cells, minN.row, dimCol))
		if maxDim == "" && minDim == "" {
			continue
		}
		parts := make([]string, 0, 2)
		if maxDim != "" {
			parts = append(parts, fmt.Sprintf("数值最大的维度是「%s」（%s）", maxDim, fmtFactNumber(maxN.value)+info.suffix))
		}
		if minDim != "" {
			parts = append(parts, fmt.Sprintf("数值最小的维度是「%s」（%s）", minDim, fmtFactNumber(minN.value)+info.suffix))
		}
		rankIdxByCol[c] = len(out)
		makeFact("table_rank", "表格列「"+label+"」： "+strings.Join(parts, "；"), factRequirementMay)
	}

	// 主指标列有排名事实时，其极值是本页最该讲清的结论，标为必须讲到；
	// 只有 1 行数据没有排名时，以范围事实兜底为必现。
	if idx, ok := rankIdxByCol[infos[primaryIdx].col]; ok {
		out[idx].Requirement = factRequirementMust
	} else if idx, ok := statIdxByCol[infos[primaryIdx].col]; ok && len(infos[primaryIdx].nums) == 1 {
		out[idx].Requirement = factRequirementMust
	}

	// 第二遍：派生洞察（可选引用，总数受限，避免 prompt 被明细淹没）。
	derived := make([]draftFact, 0, 8)
	addDerived := func(kind, value string) {
		if len(derived) >= 6 {
			return
		}
		derived = append(derived, draftFact{
			SlideID:     slideID,
			ShapeID:     strings.TrimSpace(sh.ID),
			ElementKind: "table",
			Kind:        kind,
			Value:       value,
			Confidence:  1.0,
			Source:      "structural",
			Requirement: factRequirementMay,
		})
	}
	ordered := append([]colInfo{infos[primaryIdx]}, append(append([]colInfo{}, infos[:primaryIdx]...), infos[primaryIdx+1:]...)...)
	for _, info := range ordered {
		c := info.col
		label := colLabel(c)
		nums := info.nums
		first, last := nums[0], nums[len(nums)-1]

		if info.suffix != "%" && !isRateLikeHeader(label) && len(nums) >= 2 {
			sum := 0.0
			maxN := nums[0]
			for _, n := range nums {
				sum += n.value
				if n.value > maxN.value {
					maxN = n
				}
			}
			avg := sum / float64(len(nums))
			addDerived("table_total", fmt.Sprintf("表格列「%s」合计为 %s，平均为 %s", label,
				fmtFactNumber(round2(sum))+info.suffix, fmtFactNumber(round2(avg))+info.suffix))
			if sum > 0 && maxN.value > 0 {
				maxDim := strings.TrimSpace(cellAt(cells, maxN.row, dimCol))
				if maxDim != "" {
					addDerived("table_share", fmt.Sprintf("表格列「%s」中「%s」占比最高，约为 %s",
						label, maxDim, fmtPercent1(maxN.value/sum*100)))
				}
			}
		}
		if len(nums) >= 2 && first.value != last.value {
			firstDim := strings.TrimSpace(cellAt(cells, first.row, dimCol))
			lastDim := strings.TrimSpace(cellAt(cells, last.row, dimCol))
			if firstDim != "" && lastDim != "" {
				delta := last.value - first.value
				change := fmt.Sprintf("增加 %s", fmtFactNumber(round2(math.Abs(delta)))+info.suffix)
				if delta < 0 {
					change = fmt.Sprintf("减少 %s", fmtFactNumber(round2(math.Abs(delta)))+info.suffix)
				}
				if first.value != 0 {
					change += fmt.Sprintf("（变化率 %s）", fmtPercent1(math.Abs(delta/first.value)*100))
				}
				addDerived("table_change", fmt.Sprintf("表格列「%s」从「%s」的 %s 变为「%s」的 %s，%s",
					label, firstDim, fmtFactNumber(first.value)+info.suffix,
					lastDim, fmtFactNumber(last.value)+info.suffix, change))
			}
		}
	}
	return append(out, derived...)
}

// round2 把派生指标保留两位小数，避免浮点尾差污染事实文本与实体校验。
func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
