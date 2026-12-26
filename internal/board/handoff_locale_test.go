package board

import (
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestHandoffReportLocale(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"tw", "tw"},
		{"TW", "tw"},
		{"zh-TW", "tw"},
		{"zh_tw", "tw"},
		{"zh-HK", "tw"},
		{"zh_MO", "tw"},
		{"zh-Hant", "tw"},
		{"zh-Hant-TW", "tw"},
		{"zh_Hant_HK", "tw"},
		{"繁體中文", "tw"},
		{"繁体中文", "tw"},
		{"tw_GH", ""},
		{"tw-GH", ""},
		{"zh-CN", "cn"},
		{"zh_SG", "cn"},
		{"zh", "cn"},
		{"中文", "cn"},
		{"简体中文", "cn"},
		{"en-US", "en"},
		{"", "en"},
		{"ja-JP", "ja"},
		{"ko-KR", "ko"},
		{"de-DE", "de"},
		{"fr-CA", ""},
	}
	for _, tc := range cases {
		testassert.Eq(t, HandoffReportLocale(tc.input), tc.want, "input=%q", tc.input)
	}
}
