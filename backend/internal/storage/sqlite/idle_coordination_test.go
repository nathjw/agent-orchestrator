package sqlite

import (
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

func idleTurn(t testing.TB, db *sql.DB, id, handled string) {
	t.Helper()
	idleExec(t, db, `INSERT INTO conversation_turns(id,conversation_id,handled_by_session_id,state,requested_at,completed_at) VALUES(?,'conversation',?,'completed',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, id, handled)
}

func idleMessage(t testing.TB, db *sql.DB, id, turn, role, delivery, text string) {
	t.Helper()
	idleExec(t, db, `INSERT INTO conversation_messages(id,conversation_id,turn_id,sequence,role,origin,text,client_message_id,created_at,updated_at)
 SELECT ?,'conversation',NULLIF(?,''),COALESCE(MAX(sequence),0)+1,?,'provider',?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP FROM conversation_messages`, id, turn, role, text, delivery)
}

func idleConversation(t testing.TB, db *sql.DB) {
	t.Helper()
	idleProjects(t, db)
	for _, id := range []string{"original", "current", "handler", "outsider"} {
		idleSession(t, db, id, "p", "")
	}
	idleExec(t, db, `INSERT INTO conversations(id,scope,project_id,session_id,current_session_id,created_at,updated_at) VALUES('conversation','session','p','original','current',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	idleTurn(t, db, "turn", "handler")
	idleMessage(t, db, "input", "turn", "user", "delivery", "input")
	idleMessage(t, db, "old-answer", "turn", "assistant", "", "older answer")
	idleMessage(t, db, "answer", "turn", "assistant", "assistant-delivery", "latest answer")
	idleMessage(t, db, "detached", "", "user", "detached-delivery", "no turn")
}

func idleLegacyTurn(t testing.TB, db *sql.DB, args gen.CoordinationChatTurnParams) (gen.CoordinationChatTurnRow, error) {
	t.Helper()
	var row gen.CoordinationChatTurnRow
	err := db.QueryRow(legacyCoordinationChatTurn, sql.Named("client_message_id", args.ClientMessageID), sql.Named("turn_id", args.TurnID), sql.Named("session_id", args.SessionID)).Scan(
		&row.ID, &row.State, &row.ErrorMessage, &row.RequestedAt, &row.StartedAt, &row.CompletedAt, &row.ResultExcerpt)
	return row, err
}

func TestIdleCoordinationLookupPreservesDelivery(t *testing.T) {
	db := idleDB(t)
	idleConversation(t, db)
	type lookup struct{ name, session, message, turn, want string }
	cases := []lookup{
		{"by message", "handler", "delivery", "", "turn"},
		{"by turn", "handler", "", "turn", "turn"},
		{"original conversation owner", "original", "delivery", "", "turn"},
		{"current conversation owner", "current", "delivery", "", "turn"},
		{"foreign owner", "outsider", "delivery", "", ""},
		{"foreign owner by turn", "outsider", "", "turn", ""},
		{"missing delivery", "handler", "missing", "", ""},
		{"missing turn", "handler", "", "missing", ""},
		{"blank selectors", "handler", "", "", ""},
		{"assistant is not a delivery", "handler", "assistant-delivery", "", ""},
		{"detached message", "handler", "detached-delivery", "", ""},
		{"both selectors same turn", "handler", "delivery", "turn", "turn"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := gen.CoordinationChatTurnParams{SessionID: domain.SessionID(tc.session), ClientMessageID: tc.message, TurnID: tc.turn}
			got, err := gen.New(db).CoordinationChatTurn(t.Context(), args)
			old, oldErr := idleLegacyTurn(t, db, args)
			if tc.want == "" {
				if !errors.Is(err, sql.ErrNoRows) || !errors.Is(oldErr, sql.ErrNoRows) {
					t.Fatalf("old=%+v %v new=%+v %v", old, oldErr, got, err)
				}
				return
			}
			if err != nil || oldErr != nil || !reflect.DeepEqual(old, got) || got.ID != tc.want || got.ResultExcerpt != "latest answer" {
				t.Fatalf("old=%+v %v new=%+v %v", old, oldErr, got, err)
			}
		})
	}
	for _, depth := range []int{1, 32, 33} {
		t.Run(fmt.Sprintf("promotion-depth-%d", depth), func(t *testing.T) {
			idleExec(t, db, "SAVEPOINT promotion")
			defer idleExec(t, db, "ROLLBACK TO promotion; RELEASE promotion")
			previous := "turn"
			for n := 1; n <= depth; n++ {
				next := fmt.Sprintf("promoted-%d", n)
				// The original query checks ownership at delivery, not again after promotion.
				idleTurn(t, db, next, "outsider")
				idleExec(t, db, `UPDATE conversation_turns SET batched_input=1,promoted_to_turn_id=? WHERE id=?`, next, previous)
				previous = next
			}
			idleMessage(t, db, "promoted-answer", previous, "assistant", "", "promoted answer")
			for _, byID := range []bool{false, true} {
				args := gen.CoordinationChatTurnParams{SessionID: "handler", ClientMessageID: "delivery", TurnID: ""}
				if byID {
					args.ClientMessageID = ""
					args.TurnID = "turn"
				}
				got, err := gen.New(db).CoordinationChatTurn(t.Context(), args)
				old, oldErr := idleLegacyTurn(t, db, args)
				if depth > 32 {
					if !errors.Is(err, sql.ErrNoRows) || !errors.Is(oldErr, sql.ErrNoRows) {
						t.Fatalf("promotion bound changed: %v %v", oldErr, err)
					}
					continue
				}
				if err != nil || oldErr != nil || !reflect.DeepEqual(old, got) || got.ID != previous || got.ResultExcerpt != "promoted answer" {
					t.Fatalf("old=%+v %v new=%+v %v", old, oldErr, got, err)
				}
			}
		})
	}
}

func BenchmarkIdleCoordinationLookup(b *testing.B) {
	for _, optimized := range []bool{false, true} {
		name := "before"
		if optimized {
			name = "after"
		}
		b.Run(name, func(b *testing.B) {
			db := idleDB(b)
			idleConversation(b, db)
			idleExec(b, db, "BEGIN")
			for n := 0; n < 3000; n++ {
				id := fmt.Sprintf("historical-%04d", n)
				idleTurn(b, db, id, "handler")
				idleMessage(b, db, id, id, "user", "unrelated-"+id, "synthetic historical message")
			}
			idleExec(b, db, "COMMIT")
			args := gen.CoordinationChatTurnParams{SessionID: "handler", ClientMessageID: "delivery", TurnID: ""}
			q := gen.New(db)
			b.ResetTimer()
			for b.Loop() {
				var row gen.CoordinationChatTurnRow
				var err error
				if optimized {
					row, err = q.CoordinationChatTurn(b.Context(), args)
				} else {
					row, err = idleLegacyTurn(b, db, args)
				}
				if err != nil || row.ID != "turn" {
					b.Fatalf("%+v %v", row, err)
				}
			}
		})
	}
}

// Original query retained as a differential correctness and benchmark reference.
const legacyCoordinationChatTurn = `WITH RECURSIVE delivered_turn(id, depth) AS (
    SELECT t.id, 0 FROM conversation_turns t
    WHERE ((:client_message_id <> '' AND EXISTS (
        SELECT 1 FROM conversation_messages m WHERE m.turn_id = t.id AND m.role = 'user'
        AND m.client_message_id = :client_message_id))
        OR (:turn_id <> '' AND t.id = :turn_id)) AND
        (t.handled_by_session_id = :session_id OR EXISTS(
            SELECT 1 FROM conversations c WHERE c.id = t.conversation_id AND
            (c.session_id = :session_id OR c.current_session_id = :session_id)))
    UNION ALL
    SELECT t.promoted_to_turn_id, delivered_turn.depth + 1
    FROM delivered_turn JOIN conversation_turns t ON t.id = delivered_turn.id
    WHERE t.batched_input = 1 AND t.promoted_to_turn_id IS NOT NULL AND delivered_turn.depth < 32
)
SELECT t.id, t.state, t.error_message, t.requested_at, t.started_at, t.completed_at,
    COALESCE((SELECT a.text FROM conversation_messages a WHERE a.turn_id = t.id AND a.role = 'assistant'
        ORDER BY a.sequence DESC LIMIT 1), '') AS result_excerpt
FROM delivered_turn JOIN conversation_turns t ON t.id = delivered_turn.id
WHERE t.batched_input = 0 OR t.promoted_to_turn_id IS NULL
ORDER BY delivered_turn.depth DESC LIMIT 1;`
