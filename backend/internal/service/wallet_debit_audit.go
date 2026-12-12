package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A diagnostic receipt lives outside the balance transaction, so rollback cannot
// erase the attempted debit. No API key value, request body or raw client ID is saved.
type walletDebitObservation struct {
	At          time.Time `json:"at"`
	RequestHash string    `json:"request_sha256"`
	Fingerprint string    `json:"fingerprint"`
	Key         int64     `json:"key_id"`
	User        int64     `json:"user_id"`
	Team        *int64    `json:"team_id,omitempty"`
	Account     int64     `json:"account_id"`
	Group       *int64    `json:"group_id,omitempty"`
	Model       string    `json:"model,omitempty"`
	Amount      string    `json:"amount"`
	Rate        float64   `json:"rate"`
	Input       int       `json:"input_tokens"`
	Output      int       `json:"output_tokens"`
	CacheRead   int       `json:"cache_read_tokens"`
	CacheWrite  int       `json:"cache_write_tokens"`
	Images      int       `json:"images"`
	Videos      int       `json:"videos"`
}

var debitAuditDir = os.Getenv("SUB2API_WALLET_DEBIT_AUDIT_DIR")
var debitAuditModel = regexp.MustCompile(`^[a-zA-Z0-9_./:-]{1,120}$`)
var debitAuditFile struct {
	sync.Mutex
	file        *os.File
	path        string
	lastWarning time.Time
}

func recordWalletDebitAttempt(cmd *UsageBillingCommand, usage *UsageLog) {
	if debitAuditDir == "" || cmd == nil || usage == nil || cmd.BalanceCost <= 0 || cmd.RequestID == "" {
		return
	}
	now := time.Now().UTC()
	id := sha256.Sum256([]byte(cmd.RequestID))
	model := usage.Model
	if !debitAuditModel.MatchString(model) || strings.Contains(strings.ToLower(model), "sk-") {
		model = ""
	}
	record := walletDebitObservation{
		At: now, RequestHash: hex.EncodeToString(id[:]), Fingerprint: cmd.RequestFingerprint,
		Key: cmd.APIKeyID, User: cmd.UserID, Team: cmd.TeamID, Account: cmd.AccountID, Group: usage.GroupID,
		Model: model, Amount: strconv.FormatFloat(cmd.BalanceCost, 'f', 8, 64), Rate: usage.RateMultiplier,
		Input: usage.InputTokens, Output: usage.OutputTokens, CacheRead: usage.CacheReadTokens,
		CacheWrite: usage.CacheCreationTokens, Images: usage.ImageCount, Videos: usage.VideoCount,
	}
	line, err := json.Marshal(record)
	path := filepath.Join(debitAuditDir, now.Format("20060102T15")+".jsonl")
	debitAuditFile.Lock()
	defer debitAuditFile.Unlock()
	if err == nil && (debitAuditFile.file == nil || path != debitAuditFile.path) {
		if debitAuditFile.file != nil {
			_ = debitAuditFile.file.Close()
			debitAuditFile.file = nil
		}
		debitAuditFile.file, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
		debitAuditFile.path = path
	}
	if err == nil {
		_, err = debitAuditFile.file.Write(append(line, '\n'))
	}
	if err != nil && now.Sub(debitAuditFile.lastWarning) >= time.Minute {
		debitAuditFile.lastWarning = now
		log.Printf("billing.wallet_debit_audit_write_failed: %T", err)
	}
}
