# Keel

個人財務後端（Go + PostgreSQL 18，模組化單體），程式碼在 `backend/`（Go module `keel`）。

## 本機開發（Git Bash）

### 1. 啟動資料庫

```bash
docker compose up -d db
```

資料庫對外埠為 `5433`。第一次初始化時會執行 `deploy/local/initdb/`，建立：

- `keel_owner`：執行 migration 的角色（資料庫擁有者）
- `keel_app`：執行期間連線的角色（`NOBYPASSRLS`，受 RLS 約束）
- `keel` 資料庫（擁有者為 `keel_owner`）

注意：initdb 只會在 volume 為空時執行。若 volume 是在加入這些設定前建立的，請重建 volume（會清除本機資料）：

```bash
docker compose down -v
docker compose up -d db
```

或保留資料，手動建立資料庫：

```bash
docker compose exec -T db psql -U postgres -c "CREATE DATABASE keel OWNER keel_owner"
```

### 2. 啟動 API

```bash
cd backend
APP_ENV=dev \
DATABASE_URL=postgres://keel_app:keel_app@localhost:5433/keel \
MIGRATE_DATABASE_URL=postgres://keel_owner:keel_owner@localhost:5433/keel \
go run ./cmd/api
```

- 啟動時以 `MIGRATE_DATABASE_URL`（`keel_owner`）執行 migration；未設定時會記錄一行訊息並略過 migration。
- `APP_ENV` 必須是 `dev`（目前只有開發用的身分驗證）。
- 預設埠為 `8080`，可用 `PORT` 變更。

確認服務正常：

```bash
curl http://localhost:8080/healthz
```

開發用身分驗證以 `Authorization: Bearer dev:<subject>` 指定使用者，例如：

```bash
curl -H "Authorization: Bearer dev:alice" http://localhost:8080/v1/events
```

### 3. 執行測試

```bash
cd backend
go test ./...
```

測試需要資料庫已啟動。每個測試會從範本資料庫複製一份全新的資料庫；範本名稱為 `keel_template_<migration 雜湊>`，migration 檔案有變更時會自動重建，不需要手動刪除。管理連線預設為 `postgres://postgres:postgres@localhost:5433/postgres`，可用 `TEST_ADMIN_DATABASE_URL` 變更。

### 4. 執行排程工作

依週期性範本產生到期的草稿：

```bash
cd backend
DATABASE_URL=postgres://keel_app:keel_app@localhost:5433/keel go run ./cmd/job -task=recurring
```

可加上 `-today=YYYY-MM-DD` 指定「今天」（預設為 Asia/Taipei 的今天）。

### 5. 價格與匯率排程工作

美股收盤價與 USD/TWD 匯率來自 [Tiingo](https://www.tiingo.com)：到 tiingo.com 註冊免費帳號，在帳號的 API 頁面取得 token，並以環境變數 `TIINGO_TOKEN` 提供（下方指令中的 `your_tiingo_token` 請換成你的 token）。沒有 token 時，美股與匯率會以 `no_token` 記為失敗並以 1 結束。台股收盤價來自證交所 OpenAPI，不需要 token。

```bash
cd backend

# 每天 07:00（Asia/Taipei）：先產生週期性草稿，再抓美股與 USD/TWD
DATABASE_URL=postgres://keel_app:keel_app@localhost:5433/keel \
TIINGO_TOKEN=your_tiingo_token \
go run ./cmd/job -task=daily

# 平日 15:30（Asia/Taipei）：抓台股收盤價
DATABASE_URL=postgres://keel_app:keel_app@localhost:5433/keel \
go run ./cmd/job -task=market-tw
```

只會抓有啟用標的的代號；每個代號從已存最新日期的隔天開始抓，沒有資料時回溯 30 天。日誌只記錄寫入筆數，以及失敗的市場、代號與代碼。任一代號抓取失敗，或台股代號不在證交所回應中（例如上櫃的債券 ETF，記為 `missing`）時，工作會以 1 結束。
