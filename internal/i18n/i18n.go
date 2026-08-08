// Package i18n 给命令行日志提供中英双语。**默认英语**,用 -lang zh 切中文。
//
// 刻意做得很小:一个 key→文案的查表,不引第三方库、不做复数/性别变位 ——
// 日志文案就这点需求,再多就是过度设计。
//
// 约定:key 用 "模块.事件" 命名;带参数的文案两种语言必须**参数个数与顺序一致**,
// 否则 Printf 会输出 %!v(MISSING)。改文案时两边一起改。
package i18n

import "fmt"

const (
	EN = "en"
	ZH = "zh"
)

var current = EN

// Set 设置语言。只认 "zh" 与 "en",其他值一律回落英语(不报错,避免因为拼错语言码就起不来)。
func Set(lang string) {
	if lang == ZH {
		current = ZH
		return
	}
	current = EN
}

// Lang 返回当前语言码。
func Lang() string { return current }

// T 取当前语言下 key 对应的文案;带参数时按 Printf 语义格式化。
// key 不存在时原样返回 key —— 宁可露出个丑陋的 key,也好过悄悄吞掉一条日志。
func T(key string, args ...any) string {
	m := en
	if current == ZH {
		m = zh
	}
	s, ok := m[key]
	if !ok {
		if s, ok = en[key]; !ok { // 中文表漏了就退回英文表
			return key
		}
	}
	if len(args) == 0 {
		return s
	}
	return fmt.Sprintf(s, args...)
}
