package svcinstall

import "testing"

func TestTaskErrorCodePage(t *testing.T) {
	const msg = "错误: 拒绝访问。"
	for _, raw := range []string{msg, "\xb4\xed\xce\xf3: \xbe\xdc\xbe\xf8\xb7\xc3\xce\xca\xa1\xa3"} {
		if got := string(decodeTaskError([]byte(raw), 936)); got != msg {
			t.Fatalf("decoded %q", got)
		}
	}
}
