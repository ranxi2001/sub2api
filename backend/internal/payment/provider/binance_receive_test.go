//go:build unit

package provider

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestBinancePersonalReceiveLinkValidation(t *testing.T) {
	require.True(t, ValidBinanceReceiveLink("https://app.binance.com/uni-qr/fixture"))
	for _, link := range []string{"https://app.binance.com.evil.example/uni-qr/x", "javascript:alert(1)", "https://user@app.binance.com/uni-qr/x", "https://app.binance.com:444/uni-qr/x", "https://app.binance.com/"} {
		require.False(t, ValidBinanceReceiveLink(link))
	}
	_, err := NewBinancePay("1", map[string]string{"apiKey": "fixture", "secretKey": "fixture", "receiverId": "123", "receiveLink": "https://evil.example/x"})
	require.Error(t, err)
}
