package clientfactory

import (
	"net/http"
	"strings"

	"github.com/dujiao-next/internal/crypto"
	semiautocontract "github.com/dujiao-next/internal/modules/semiauto/contract"
	semiautodomain "github.com/dujiao-next/internal/modules/semiauto/domain"
	"github.com/dujiao-next/internal/semiautoapi"
)

// Factory 负责加密/解密半自动渠道登录 Cookie 并构造对应的 semiautoapi.Adapter。
type Factory struct {
	encryptKey []byte
	httpClient *http.Client
}

var _ semiautocontract.ClientOpener = (*Factory)(nil)

func New(appSecretKey string) *Factory {
	return &Factory{
		encryptKey: crypto.DeriveKey(appSecretKey),
	}
}

func NewWithHTTPClient(appSecretKey string, httpClient *http.Client) *Factory {
	return &Factory{
		encryptKey: crypto.DeriveKey(appSecretKey),
		httpClient: httpClient,
	}
}

func (f *Factory) EncryptSecret(plaintext string) (string, error) {
	cleaned := semiautoapi.NormalizeCookieHeader(plaintext)
	if cleaned == "" {
		return "", semiautocontract.ErrChannelCookieMissing
	}
	return crypto.Encrypt(f.encryptKey, cleaned)
}

func (f *Factory) Open(channel *semiautodomain.Channel) (semiautoapi.Adapter, error) {
	if channel == nil {
		return nil, semiautocontract.ErrChannelNotFound
	}
	if strings.TrimSpace(channel.CookieEncrypted) == "" {
		return nil, semiautocontract.ErrChannelCookieMissing
	}
	cookie, err := crypto.Decrypt(f.encryptKey, channel.CookieEncrypted)
	if err != nil {
		return nil, err
	}
	return semiautoapi.NewAdapter(semiautoapi.Config{
		ChannelType: channel.ChannelType,
		BaseURL:     channel.BaseURL,
		Cookie:      cookie,
		UserAgent:   channel.UserAgent,
		HTTPClient:  f.httpClient,
	})
}
