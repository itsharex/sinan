package searchtext

import (
	"slices"
	"testing"
)

func TestAliasesKeepNormalizedOriginalsAndRemoveDuplicates(t *testing.T) {
	aliases := Aliases(" Tool ", "tool", "", "工具", "工具")
	if len(aliases) < 2 || aliases[0] != "tool" || !slices.Contains(aliases, "工具") {
		t.Fatal("original text lost")
	}
	seen := map[string]bool{}
	for _, alias := range aliases {
		if alias == "" || seen[alias] {
			t.Fatal("empty or duplicate alias")
		}
		seen[alias] = true
	}
}

func TestMandarinAliasesIncludeSpacedCompactAndInitialForms(t *testing.T) {
	aliases := Aliases("设置", "插件管理", "文件资源管理器", "计算器", "微信")
	for _, want := range []string{
		"设置", "she zhi", "shezhi", "sz",
		"插件管理", "cha jian guan li", "chajianguanli", "cjgl",
		"文件资源管理器", "wen jian zi yuan guan li qi", "wenjianziyuanguanliqi", "wjzyglq",
		"计算器", "ji suan qi", "jisuanqi", "jsq",
		"微信", "wei xin", "weixin", "wx",
	} {
		if !slices.Contains(aliases, want) {
			t.Fatalf("missing alias %q in %v", want, aliases)
		}
	}
}

func TestMandarinMixedAliasesKeepLatinAndDigits(t *testing.T) {
	aliases := Aliases("WPS文字", "微信 WeChat", "记事本2")
	for _, want := range []string{
		"wps文字", "wpswenzi", "wwz",
		"微信 wechat", "weixinwechat", "wxw",
		"记事本2", "jishiben2", "jsb",
	} {
		if !slices.Contains(aliases, want) {
			t.Fatalf("missing mixed alias %q in %v", want, aliases)
		}
	}
}
