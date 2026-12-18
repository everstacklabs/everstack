package runtime

import (
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/stretchr/testify/require"
)

func TestPGRecoveryRetainsUsageAcrossGapAndRestart(t *testing.T) {
	db := pgscratch.New(t, "turn_recovery")
	pgscratch.MustExec(t, db, `CREATE TABLE agent_sessions(id TEXT PRIMARY KEY,agent_id TEXT,instance_id TEXT,status TEXT,turn_count INT,total_tokens INT,completed_at TIMESTAMPTZ,updated_at TIMESTAMPTZ);
 CREATE TABLE agent_session_turns(session_id TEXT,turn_number INT,user_input TEXT,assistant_output TEXT,tool_calls JSONB,status TEXT,created_at TIMESTAMPTZ,total_tokens INT DEFAULT 0,PRIMARY KEY(session_id,turn_number));
 INSERT INTO agent_sessions VALUES ('mine',null,'local','running',2,9),('other',null,'remote','running',0,0);
 INSERT INTO agent_session_turns(session_id,turn_number,total_tokens) VALUES('mine',1,4),('mine',3,5);`)
	FailOrphanedSessions(db, "local")
	FailOrphanedSessions(db, "local")
	var n, total, last int
	require.NoError(t, db.QueryRow(`SELECT turn_count,total_tokens,(SELECT MAX(turn_number) FROM agent_session_turns WHERE session_id='mine') FROM agent_sessions WHERE id='mine'`).Scan(&n, &total, &last))
	require.Equal(t, 3, n)
	require.Equal(t, 9, total)
	require.Equal(t, 4, last)
	var status string
	require.NoError(t, db.Get(&status, `SELECT status FROM agent_sessions WHERE id='other'`))
	require.Equal(t, "running", status)
}
