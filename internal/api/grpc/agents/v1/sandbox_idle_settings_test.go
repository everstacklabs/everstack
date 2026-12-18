package v1

import (
	"database/sql"
	"encoding/json"
	"testing"

	sandboxlc "github.com/everstacklabs/everstack/internal/orchestrator/sandbox"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestSandboxIntervalJSONDistinguishesDisabledFromDefault(t *testing.T) {
	for _, mins := range []sql.NullInt64{{}, {Valid: true}, {Int64: 15, Valid: true}} {
		msg := lifecycleRowToProto(&sandboxlc.Row{Persistent: true, AutoStopMinutes: mins})
		b, err := protojson.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		var reply struct {
			AutoStopConfigured bool
			AutoStopInterval   int64
		}
		if err = json.Unmarshal(b, &reply); err != nil {
			t.Fatal(err)
		}
		if reply.AutoStopConfigured != mins.Valid || reply.AutoStopInterval != mins.Int64 {
			t.Errorf("interval %+v returned %s", mins, b)
		}
	}
}
