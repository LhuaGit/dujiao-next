package clientfactory

import (
	"strings"

	"github.com/dujiao-next/internal/crypto"
	smsreceivecontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	smsreceivedomain "github.com/dujiao-next/internal/modules/smsreceive/domain"
	"github.com/dujiao-next/internal/smsapi"
)

// Factory 负责解密接码渠道 API Key 并创建对应协议的 smsapi.Adapter。
type Factory struct {
	encryptKey []byte
}

var _ smsreceivecontract.ClientOpener = (*Factory)(nil)

func New(appSecretKey string) *Factory {
	return &Factory{
		encryptKey: crypto.DeriveKey(appSecretKey),
	}
}

func (f *Factory) EncryptSecret(plaintext string) (string, error) {
	return crypto.Encrypt(f.encryptKey, strings.TrimSpace(plaintext))
}

func (f *Factory) Open(provider *smsreceivedomain.Provider) (smsapi.Adapter, error) {
	if provider == nil {
		return nil, smsreceivecontract.ErrProviderNotFound
	}
	apiKey, err := crypto.Decrypt(f.encryptKey, provider.APIKey)
	if err != nil {
		return nil, err
	}
	return smsapi.NewAdapter(smsapi.Config{
		Protocol: provider.Protocol,
		BaseURL:  provider.BaseURL,
		APIKey:   apiKey,
	})
}
