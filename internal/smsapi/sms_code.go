package smsapi

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	smsKeywordPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)(?:code|otp|verification|verify|验证码|驗證碼)[:：\s]+(\d{4,8})`),
		regexp.MustCompile(`(?i)(?:is|:|：)\s*(\d{4,8})\s*(?:for|to|\.|。|$)`),
	}
	smsStandalonePattern = regexp.MustCompile(`\b(\d{4,8})\b`)
)

// NormalizePhone 将上游返回的号码规整为 +<digits> 格式。
func NormalizePhone(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	if strings.HasPrefix(value, "+") {
		digits := onlyDigits(value[1:])
		if digits == "" {
			return ""
		}
		return "+" + digits
	}
	if strings.HasPrefix(value, "00") {
		digits := onlyDigits(value[2:])
		if digits == "" {
			return ""
		}
		return "+" + digits
	}
	digits := onlyDigits(value)
	if digits == "" {
		return ""
	}
	return "+" + digits
}

// DigitsOnly 返回不含前导 + 或 00 的纯数字手机号（适配 NexSMS 等无加号协议）。
func DigitsOnly(raw string) string {
	value := strings.TrimSpace(raw)
	if strings.HasPrefix(value, "+") {
		value = value[1:]
	} else if strings.HasPrefix(value, "00") {
		value = value[2:]
	}
	return onlyDigits(value)
}

func onlyDigits(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// ExtractSMSCode 从完整短信文本或纯验证码中提取 4-8 位数字验证码，并规避常见年份误判。
func ExtractSMSCode(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}
	// 如果本身就是纯 4-8 位数字，直接返回。
	if len(text) >= 4 && len(text) <= 8 && len(onlyDigits(text)) == len(text) {
		return text
	}
	for _, pattern := range smsKeywordPatterns {
		if match := pattern.FindStringSubmatch(text); len(match) >= 2 {
			return match[1]
		}
	}
	matches := smsStandalonePattern.FindAllStringSubmatch(text, -1)
	for _, match := range matches {
		if len(match) < 2 {
			continue
		}
		code := match[1]
		if len(code) == 4 {
			if year, err := strconv.Atoi(code); err == nil && year >= 2000 && year <= 2099 {
				continue
			}
		}
		return code
	}
	return ""
}
