package webhooks

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"time"
)

// Envelope is the body of one delivery: {id, type, created_at, account_id,
// data}. Everything that queues an event builds it here, so an event reads
// the same whether an API call or a background job caused it.
func Envelope(event string, accountID int32, data any, now time.Time) ([]byte, error) {
	var id [12]byte
	_, _ = rand.Read(id[:])
	return json.Marshal(map[string]any{
		"id":         "evt_" + hex.EncodeToString(id[:]),
		"type":       event,
		"created_at": now.UTC().Format(time.RFC3339),
		"account_id": accountID,
		"data":       data,
	})
}
