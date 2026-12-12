//go:build unit

package service

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWalletDebitObservation(t *testing.T) {
	old := debitAuditDir
	debitAuditDir = t.TempDir()
	t.Cleanup(func() {
		debitAuditDir = old
		debitAuditFile.Lock()
		defer debitAuditFile.Unlock()
		if debitAuditFile.file != nil {
			_ = debitAuditFile.file.Close()
			debitAuditFile.file = nil
		}
	})
	cmd := &UsageBillingCommand{RequestID: "private-client-identifier", UserID: 26, APIKeyID: 548, BalanceCost: 0.012345678}
	cmd.Normalize()
	usage := &UsageLog{Model: "example", OutputTokens: 20, RateMultiplier: 0.13}
	recordWalletDebitAttempt(cmd, usage)
	cmd.BalanceCost = 0
	recordWalletDebitAttempt(cmd, usage)
	files, err := filepath.Glob(filepath.Join(debitAuditDir, "*.jsonl"))
	if err != nil || len(files) != 1 {
		t.Fatalf("expected one audit file: %v %v", files, err)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	var saved walletDebitObservation
	if err = json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), cmd.RequestID) || saved.RequestHash != fmt.Sprintf("%x", sha256.Sum256([]byte(cmd.RequestID))) || saved.Key != 548 || saved.Amount != "0.01234568" || saved.Output != 20 || saved.Fingerprint != cmd.RequestFingerprint {
		t.Fatalf("invalid observation: %+v", saved)
	}
}
