package settingsbrand

import (
	"strings"

	"github.com/dujiao-next/internal/constants"
	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
)

// Reader 从设置应用服务读取站点 URL 与品牌元数据。
type Reader struct {
	settings *settingsapp.Service
}

// New 创建站点品牌读取适配器。
func New(settings *settingsapp.Service) Reader {
	return Reader{settings: settings}
}

// GetSiteURL 返回配置的站点根地址。
func (r Reader) GetSiteURL() (string, error) {
	if r.settings == nil {
		return "", nil
	}
	brand, err := r.settings.GetSiteBrand()
	if err != nil {
		return "", err
	}
	return brand.SiteURL, nil
}

// GetSiteLLMsMeta 返回 llms.txt 所需的站点名称、站点描述与默认币种。
func (r Reader) GetSiteLLMsMeta() (string, string, string) {
	if r.settings == nil {
		return "", "", "CNY"
	}
	currency, _ := r.settings.GetSiteCurrency("CNY")
	if strings.TrimSpace(currency) == "" {
		currency = "CNY"
	}
	brand, _ := r.settings.GetSiteBrand()
	siteName := strings.TrimSpace(brand.SiteName)
	siteDesc := ""

	if cfg, err := r.settings.GetByKey(constants.SettingKeySiteConfig); err == nil && cfg != nil {
		if seoMap, ok := cfg["seo"].(map[string]interface{}); ok {
			siteDesc = pickSettingLocalized(seoMap["description"])
		}
		if siteDesc == "" {
			if brandMap, ok := cfg["brand"].(map[string]interface{}); ok {
				siteDesc = pickSettingLocalized(brandMap["site_description"])
			}
		}
	}
	return siteName, siteDesc, currency
}

func pickSettingLocalized(raw interface{}) string {
	if s, ok := raw.(string); ok {
		return strings.TrimSpace(s)
	}
	m, ok := raw.(map[string]interface{})
	if !ok || m == nil {
		return ""
	}
	for _, key := range []string{"zh-CN", "en-US", "zh-TW"} {
		if v, exists := m[key]; exists {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}
