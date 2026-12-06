package config

import "fmt"

const (
	DefaultDeepseekFileMaxCount       = 100
	DefaultDeepseekFileMaxBytes int64 = 1 << 30
	// Bound the Redis admission scan even for an oversized historical inventory.
	DeepseekFileInventoryScanLimit = 10000
)

func (c GatewayConfig) DeepseekFileQuota() (int, int64, error) {
	count, size := c.DeepseekFileMaxCount, c.DeepseekFileMaxBytes
	if count == 0 {
		count = DefaultDeepseekFileMaxCount
	}
	if size == 0 {
		size = DefaultDeepseekFileMaxBytes
	}
	if count < 1 || count > DeepseekFileInventoryScanLimit || size < 1 || size > 1<<50 {
		return 0, 0, fmt.Errorf("gateway DeepSeek file quota requires 1..10000 files and 1..2^50 bytes; zero uses defaults")
	}
	return count, size, nil
}
