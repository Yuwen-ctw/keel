package finance

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/core/events"
	"keel/internal/finance/accounts"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

// 同一個交易先插入引用帳戶的快照（外鍵檢查取得 FOR KEY SHARE）再確認扣款時，
// 兩個這樣的交易並行也不能死結：確認鎖帳戶列的強度不可與 KEY SHARE 衝突。
func TestConfirmBalances_AfterInsertInSameTxNoDeadlock(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	uid := testdb.NewUser(t, pool)
	acc := &accounts.Service{Pool: pool}
	newCash := func(name string) uuid.UUID {
		a, err := acc.Create(ctx, uid, accounts.Account{Name: name, Type: accounts.TypeCash, Currency: "TWD"})
		testdb.Require(t, err == nil, "create account: %v", err)
		return a.ID
	}
	cash, other := newCash("現金"), newCash("零用金")
	evs := &events.Service{Pool: pool, Modules: []events.Module{Module{}}}
	draft := func(account uuid.UUID, amount string) events.Event {
		ev, err := evs.CreateDraft(ctx, uid, events.CreateInput{Kind: "general", OccurredOn: "2026-11-01",
			Payload: map[string]json.RawMessage{ModuleName: json.RawMessage(
				fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"%s"}]}`, account, amount))}})
		testdb.Require(t, err == nil, "create draft: %v", err)
		return ev
	}
	_, err := evs.Confirm(ctx, uid, draft(cash, "1000").ID)
	testdb.Require(t, err == nil, "confirm base: %v", err)
	drafts := []events.Event{draft(other, "1"), draft(other, "1")}

	var inserted sync.WaitGroup
	inserted.Add(len(drafts))
	errs := make([]error, len(drafts))
	var wg sync.WaitGroup
	for i, ev := range drafts {
		wg.Add(1)
		go func(i int, ev events.Event) {
			defer wg.Done()
			// 每條路徑都恰好呼叫一次 Done：交易在 callback 之前就失敗時，另一個 goroutine 也不會永遠等待。
			var once sync.Once
			done := func() { once.Do(inserted.Done) }
			defer done()
			errs[i] = db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, `INSERT INTO finance.balance_snapshots (user_id, event_id, position, account_id, amount, delta)
					VALUES ($1,$2,1,$3,900,-100)`, uid, ev.ID, cash)
				done()
				if err != nil {
					return err
				}
				// 等兩個交易都持有帳戶列的 KEY SHARE 後才確認。
				inserted.Wait()
				if err := confirmBalances(ctx, tx, ev); err != nil {
					return err
				}
				_, err = tx.Exec(ctx, `UPDATE core.events SET status='confirmed', confirmed_at=clock_timestamp() WHERE id=$1`, ev.ID)
				return err
			})
		}(i, ev)
	}
	wg.Wait()
	testdb.Require(t, errs[0] == nil && errs[1] == nil, "errs %v", errs)

	var amounts []decimal.Decimal
	err = db.WithUserTx(ctx, pool, uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT amount FROM finance.balance_snapshots
			WHERE account_id=$1 AND delta IS NOT NULL ORDER BY amount DESC`, cash)
		if err != nil {
			return err
		}
		amounts, err = pgx.CollectRows(rows, pgx.RowTo[decimal.Decimal])
		return err
	})
	testdb.Require(t, err == nil, "read amounts: %v", err)
	testdb.Require(t, len(amounts) == 2 && amounts[0].String() == "900" && amounts[1].String() == "800", "amounts %v", amounts)
}
