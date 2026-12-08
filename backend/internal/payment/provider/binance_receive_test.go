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

func TestBinanceTimeoutConfiguration(t *testing.T) {
	for _, value := range []string{"", "5", "1", "60"} {
		_, err := NewBinancePay("1", map[string]string{"apiKey": "fixture", "secretKey": "fixture", "receiverId": "123", "orderTimeoutMinutes": value})
		require.NoError(t, err)
	}
	for _, value := range []string{"0", "61", "five", "5.5"} {
		_, err := NewBinancePay("1", map[string]string{"apiKey": "fixture", "secretKey": "fixture", "receiverId": "123", "orderTimeoutMinutes": value})
		require.Error(t, err)
	}
}
