package contactlink

import "testing"

func TestIsQQ(t *testing.T) {
	valid := []string{
		"10001",
		"123456789",
		"123456789012",
		"https://wpa.qq.com/msgrd?v=3&uin=123456789&site=qq&menu=yes",
		"https://qm.qq.com/q/abcDEF123",
		"https://jq.qq.com/?_wv=1027&k=abc",
		"tencent://message/?uin=123456789",
	}
	for _, v := range valid {
		if !IsQQ(v) {
			t.Errorf("expected IsQQ(%q) to be true", v)
		}
	}

	invalid := []string{
		"",
		"1234",
		"012345",
		"1234567890123",
		"12345a",
		"12345 6789",
		"javascript:alert(1)",
		"http://wpa.qq.com/msgrd?v=3&uin=123456",
		"https://example.com/qq",
		"tencent://",
	}
	for _, v := range invalid {
		if IsQQ(v) {
			t.Errorf("expected IsQQ(%q) to be false", v)
		}
	}
}

func TestIsEmailAndSupportURL(t *testing.T) {
	if !IsEmail("help@example.com") || !IsEmail("mailto:help@example.com") {
		t.Fatal("expected valid emails to pass")
	}
	if IsEmail("") || IsEmail("not-an-email") {
		t.Fatal("expected invalid emails to fail")
	}
	if !IsSupportURL("https://example.com/support") || !IsSupportURL("mailto:help@example.com") {
		t.Fatal("expected valid support URLs to pass")
	}
	if IsSupportURL("http://example.com/support") || IsSupportURL("javascript:alert(1)") {
		t.Fatal("expected invalid support URLs to fail")
	}
}
