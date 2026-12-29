// Package contactlink 统一主站与分销站客服联系方式链接的校验规则。
package contactlink

import (
	"net/mail"
	"net/url"
	"strings"
)

// IsTelegram 判断是否为 Telegram 联系链接。
func IsTelegram(value string) bool {
	return strings.HasPrefix(value, "https://telegram.me/") ||
		strings.HasPrefix(value, "https://t.me/") ||
		strings.HasPrefix(value, "tg://")
}

// IsWhatsApp 判断是否为 WhatsApp 联系链接。
func IsWhatsApp(value string) bool {
	return strings.HasPrefix(value, "https://wa.me/") ||
		strings.HasPrefix(value, "https://api.whatsapp.com/")
}

// IsQQ 判断是否为合法的 QQ 号（5-12 位数字，首位非 0）或 QQ 联系链接。
func IsQQ(value string) bool {
	if value == "" || strings.ContainsAny(value, " \t\r\n") {
		return false
	}
	if len(value) >= 5 && len(value) <= 12 && value[0] >= '1' && value[0] <= '9' {
		allDigits := true
		for i := 1; i < len(value); i++ {
			if value[i] < '0' || value[i] > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			return true
		}
	}
	if strings.HasPrefix(value, "tencent://") {
		return len(value) > len("tencent://")
	}
	for _, prefix := range []string{"https://wpa.qq.com/", "https://qm.qq.com/", "https://jq.qq.com/"} {
		if strings.HasPrefix(value, prefix) {
			parsed, err := url.Parse(value)
			return err == nil && parsed.Host != ""
		}
	}
	return false
}

// IsEmail 判断是否为合法邮箱（兼容 mailto: 前缀）。
func IsEmail(value string) bool {
	addr := strings.TrimPrefix(value, "mailto:")
	if addr == "" {
		return false
	}
	_, err := mail.ParseAddress(addr)
	return err == nil
}

// IsSupportURL 判断是否为合法的客服链接（mailto: 邮箱、tg:// 或 https:// 完整 URL）。
func IsSupportURL(value string) bool {
	if strings.HasPrefix(value, "tg://") {
		return len(value) > len("tg://")
	}
	if strings.HasPrefix(value, "mailto:") {
		return IsEmail(value)
	}
	parsed, err := url.Parse(value)
	return err == nil && parsed.Host != "" && parsed.Scheme == "https"
}
