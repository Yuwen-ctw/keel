# Keel

個人財務後端（Go + PostgreSQL 18，模組化單體），程式碼在 `backend/`（Go module `keel`）。前端是 Vue 3 + Vite + TypeScript 的 PWA，程式碼在 `frontend/`。

## 本機開發（Git Bash）

### 1. 啟動資料庫

```bash
docker compose up -d db
```

資料庫對外埠為 `5433`。docker compose 的資料庫、Auth 模擬器與 GCS 模擬器都只綁在 `127.0.0.1`，區網連不進來。第一次初始化時會執行 `deploy/local/initdb/`，建立：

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

第一次先建立本機設定檔（`.env` 不進 git）：

```bash
cp .env.example .env
```

之後每次啟動：

```bash
./scripts/dev-api.sh
```

腳本會啟動資料庫與 Firebase Auth 模擬器容器（已啟動則略過）、載入根目錄的 `.env`，先以 `go run ./cmd/migrate` 執行 migration，再以 `go run ./cmd/api` 啟動 API。環境變數都在 `.env` 調整：

- migration 由獨立程式 `cmd/migrate` 以 `MIGRATE_DATABASE_URL`（`keel_owner`，資料表擁有者）執行，跑完即結束；未設定時錯誤結束。API 本身不執行 migration，也不讀 `MIGRATE_DATABASE_URL`（腳本啟動 API 前會把它從環境變數移除）。單獨執行：`cd backend && MIGRATE_DATABASE_URL=postgres://keel_owner:keel_owner@localhost:5433/keel go run ./cmd/migrate`。
- API 以 `DATABASE_URL`（`keel_app`）連線。啟動時檢查連線角色，若是 superuser、具 `BYPASSRLS`，或是 `core` schema 擁有者（或其成員，例如 `keel_owner`），會拒絕啟動。
- 連線池上限預設 8 條、每條查詢逾時 30 秒；連線字串帶有 `pool_max_conns` 或 `statement_timeout` 參數時以連線字串為準。
- 模擬器模式（設定了 `FIREBASE_AUTH_EMULATOR_HOST`）下 API 只聽 `127.0.0.1:<PORT>`，區網無法直接連線；未設定時聽所有介面。`KEEL_LISTEN_HOST` 可明確指定監聽位址（只在容器內需要，見「建置部署映像」）。
- 登入驗證 Firebase ID 權杖。本機由 `auth` 容器（Firebase Auth 模擬器，`localhost:9099`）簽發，`.env` 設 `FIREBASE_AUTH_EMULATOR_HOST` 即啟用模擬器模式（啟動訊息會註明「模擬器 localhost:9099」）；`FIREBASE_PROJECT_ID` 用 `demo-keel`，不會連到真的 Firebase，`KEEL_FIREBASE_API_KEY` 與 `KEEL_GOOGLE_CLIENT_ID` 可留空。模擬器不驗證權杖簽章，因此模擬器模式下 `FIREBASE_PROJECT_ID` 必須以 `demo-` 開頭，否則 API 拒絕啟動。只有 `KEEL_ALLOWED_EMAILS`（逗號分隔）內的 email 能使用，其他回 403 `forbidden`。權杖必須是以 Google 登入（`firebase.sign_in_provider` 為 `google.com`，模擬器的登入流程也是）且不屬於任何 tenant；帳號被停用，或登入時間早於撤銷時間（`auth_time` 早於 Firebase 的 `tokensValidAfterTime`，例如執行過 `revokeRefreshTokens`）時回 401，這兩項帳號狀態最多快取 5 分鐘。公開設定端點為 `GET /api/v1/auth/config`。
- 預設埠為 `8080`，可用 `PORT` 變更。
- API 的路徑都在 `/api` 前綴下（例如 `/api/v1/events`），只有 `/healthz` 維持在根路徑。
- 附件儲存：設定 `BLOB_BUCKET`（值區名稱，不含 `gs://`）時直接呼叫 GCS API 存取，憑證使用 ADC；未設定時寫到本機目錄 `BLOB_DIR`（預設 `./var/blobs`）。兩者都設定時以 `BLOB_BUCKET` 為準。啟動訊息會印出目前使用哪一種。
- `KEEL_STATIC_DIR`：設定為前端建置輸出目錄（例如 `frontend/dist`）時，服務會一併提供靜態檔並以 `index.html` 作為前端路由的回退；未設定時只提供 API。所有回應都帶安全標頭。

確認服務正常：

```bash
curl http://localhost:8080/healthz
```

API 只接受 Firebase ID 權杖。本機先向模擬器取得權杖（email 可換成任意值，需在 `KEEL_ALLOWED_EMAILS` 內才能使用）：

```bash
TOKEN=$(curl -s -X POST "http://localhost:9099/identitytoolkit.googleapis.com/v1/accounts:signInWithIdp?key=fake-api-key" \
  -H 'Content-Type: application/json' \
  -d '{"postBody":"id_token={\"sub\":\"me\",\"email\":\"me@example.com\",\"email_verified\":true}&providerId=google.com","requestUri":"http://localhost","returnSecureToken":true}' \
  | sed -E 's/.*"idToken": *"([^"]+)".*/\1/')
curl -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/v1/events
```

把 `sub` 與 `email` 一起改成不在名單內的帳號（例如 `x`、`x@example.com`）會回 403 `forbidden`；模擬器以 `sub` 辨識帳號，只改 email 時仍沿用先前的 email。

### 3. 執行測試

```bash
cd backend
go test ./...
```

GCS 附件儲存（`blob.GCS`）的整合測試需要 fake-gcs-server，未設定 `STORAGE_EMULATOR_HOST` 時自動略過：

```bash
docker compose --profile gcs up -d gcs
cd backend
STORAGE_EMULATOR_HOST=localhost:9023 go test ./internal/blob/
```

測試需要資料庫已啟動。每個測試會從範本資料庫複製一份全新的資料庫；範本名稱為 `keel_template_<migration 雜湊>`，migration 檔案有變更時會自動重建，不需要手動刪除。管理連線預設為 `postgres://postgres:postgres@localhost:5433/postgres`，可用 `TEST_ADMIN_DATABASE_URL` 變更。

### 4. 每日排程工作

只有一個排程工作 `daily`，每天 07:30 與 15:30（Asia/Taipei）各執行一次，依序：

1. 週期性草稿：依範本產生到期的草稿
2. 美股收盤價與 USD/TWD 匯率
3. 台股收盤價
4. 月底淨值快照（見第 6 節）
5. 附件清理（見第 6.1 節）

每個步驟都可以重複執行（草稿以唯一索引防重複、價格同日覆寫、快照已存在即略過）。某步驟失敗不會中斷後面的步驟，但工作以 1 結束；下一次執行就是自動重試。

每個步驟各有執行期限：週期性草稿 3 分鐘、美股與匯率 4 分鐘、台股 2 分鐘、月底快照 3 分鐘、附件清理 2 分鐘，合計 14 分鐘，小於 Cloud Run 工作的 15 分鐘逾時。步驟逾時只讓該步驟失敗（日誌記「步驟逾時」），後面的步驟照常以自己的期限執行。週期性草稿與美股在範本、代號之間檢查期限，逾時時停止並在日誌記錄尚未處理的數量（`remaining`）。

```bash
cd backend
DATABASE_URL=postgres://keel_app:keel_app@localhost:5433/keel go run ./cmd/job
```

要補跑任何步驟就再執行一次整個工作。可加上 `-today=YYYY-MM-DD` 指定「今天」（預設為 Asia/Taipei 的今天）。附件清理讀取與 API 相同的 `BLOB_BUCKET`／`BLOB_DIR`。工作與 API 一樣以 `keel_app` 連線並在啟動時檢查角色；查詢逾時預設放寬為 5 分鐘（連線字串的 `statement_timeout` 優先）。

### 5. 價格與匯率

三個價格來源都不需要金鑰：美股收盤價與 USD/TWD 匯率來自 Yahoo Finance chart 端點，台股上市收盤價來自證交所 OpenAPI，上櫃（含債券 ETF）收盤價來自櫃買中心 OpenAPI。Yahoo Finance 為非官方端點，可能被限流（HTTP 429），失敗時會記為 `http_429`，下一次執行再補。台股來源只提供最新交易日，早上那次會補上前一交易日、下午那次補上當天。

只會抓有啟用標的的代號；美股每個代號從已存最新日期往前 7 天重抓（Yahoo 盤中會回傳未收盤的價格，重抓可修正），沒有資料時回溯 30 天。日誌只記錄寫入筆數，以及失敗的市場、代號與代碼。任一代號抓取失敗、台股代號不在證交所與櫃買中心任一回應中（記為 `missing`），或其中一個台股來源失敗（記為 `*`）時，工作會以 1 結束。

單一外部回應上限 32 MiB（目前最大的是櫃買中心全市場收盤行情，約 5 MiB），超過時該來源記為 `too_large`。台股與美股回應中單一列的日期或收盤價格式異常時，只略過該列並在日誌記錄來源與代號，其他代號照常寫入。

### 6. 月底淨值快照

每日排程在抓完價格後補產生缺的月底淨值快照。

範圍是每位使用者淨值資料起點（最早一筆已入帳餘額）所在月的月底，到「今天」上個月的月底。已有快照的月份跳過；快照寫入後不再改寫。即時計算缺價格或匯率時不寫入（記為 deferred），下次執行再補，不算失敗。任一使用者失敗時以 1 結束。日誌只記錄筆數。

#### 快照修正

快照寫入後不會自動改寫。月底前漏更新餘額、交易晚確認或價格事後更正時，在對話中請 AI 重算該月底快照：AI 呼叫 `propose_snapshot_revision` 產生 `kind=snapshot_revision` 的草稿，程式以目前已入帳的資料重算，草稿列出修正前、修正後與各帳戶差異；在草稿卡片按「確認更新」才改寫。

- 只有排程計算的快照可以修正；Excel 匯入的快照沒有明細，不能重算。
- 重算結果相同或缺價格、匯率時不產生草稿。
- 確認時再重算一次，與草稿不同（之後又有資料變動）或快照已被其他修正改寫時回 409，需重新產生。
- App 角色沒有快照的修改權限，改寫只經由資料庫函式 `analytics.apply_snapshot_revision`；修正前後保存在 `analytics.snapshot_revisions`。

### 6.1 附件清理

已被訊息引用的附件永遠保留（資料庫以 trigger 保證）。其餘的孤兒附件分三層清除：

- 上傳時寫入資料列失敗：立即刪除剛存的檔案。
- 使用者在預覽按 ✕，或上傳期間切換對話：前端呼叫 `DELETE /api/v1/attachments/{id}`（未引用 204、已引用 409、不存在 404）。
- 每日排程的附件清理步驟（寬限期 24 小時，保護剛上傳、還在輸入訊息的附件）：
  - 刪除建立超過 24 小時、未被任何訊息引用的附件（資料列與檔案）。
  - 刪除儲存區裡超過 24 小時、資料庫沒有對應資料列的檔案（含中止留下的 `.tmp-*`）。

**一個儲存區（值區或本機目錄）只給一個資料庫使用。**儲存區根目錄的 `keel-storage-owner` 記錄它屬於哪個資料庫，API 啟動時寫入（已存在時驗證）。不符時 API 拒絕啟動；排程跳過「無資料列檔案」的清理並以 1 結束，不會誤刪。在 Cloud Run 工作中（有 `CLOUD_RUN_JOB`）卻沒設 `BLOB_BUCKET` 時，清理步驟直接回報失敗。過期附件每批 500 筆分批刪除。附件依使用者分資料夾：GCS 為 `attachments/<user_id>/<uuid>`，本機為 `BLOB_DIR/<user_id>/<uuid>`；清理只看 GCS 的 `attachments/` 前綴（含其下所有資料夾），前綴下沒有資料列的物件超過 24 小時即刪除。要刪除某個使用者的所有附件檔案，可刪除整個 `attachments/<user_id>/`。本機要測 GCS 時另建開發用值區，不要指向正式值區。

日誌只記錄筆數：`cleanup: stale_rows=<n> orphan_objects=<n> failed=<n>`。

### 7. AI 對話（Gemini on Vertex AI）

對話端點 `POST /api/v1/conversations/{id}/messages` 使用 Vertex AI 上的 Gemini。沒有設定 `GOOGLE_CLOUD_PROJECT` 時，API 仍會啟動並記錄一行警告，只有此端點回 `internal`「AI 服務未設定」，其他 API 照常。

本機使用真模型的步驟：

1. 安裝 [Google Cloud CLI](https://cloud.google.com/sdk/docs/install)（`gcloud`）。
2. 登入並建立應用程式預設憑證（ADC）：

   ```bash
   gcloud auth application-default login
   ```

3. 在你的 GCP 專案啟用 Vertex AI API：

   ```bash
   gcloud services enable aiplatform.googleapis.com --project your_project_id
   ```

4. 在 `.env` 填入專案 ID，再啟動 API：

   ```bash
   # .env
   GOOGLE_CLOUD_PROJECT=your_project_id
   ```

   ```bash
   ./scripts/dev-api.sh
   ```

   啟動訊息中沒有「AI 對話端點停用」即表示模型已接上。

   | 環境變數 | 說明 | 預設 |
   |---|---|---|
   | `GOOGLE_CLOUD_PROJECT` | GCP 專案 ID，必填才會啟用 AI | 無 |
   | `GOOGLE_CLOUD_LOCATION` | Vertex AI 區域 | `global` |
   | `KEEL_GEMINI_MODELS` | 可選的 Gemini 模型，逗號分隔，第一個為預設（標題與摘要也用它），例如 `gemini-3.5-flash-lite,gemini-3.8-flash` | `gemini-3.5-flash-lite` |
   | `KEEL_AI_DAILY_TOKENS` | 每位使用者每天的 AI 計費 token 上限，`0` 表示不限制（見下方「用量與模型」） | `1000000` |
   | `KEEL_ENV` | Vertex AI 請求的 `env` 標籤（`prod`／`dev`），供 BigQuery 帳單匯出依環境拆分；真模型測試固定為 `test`；其他值啟動失敗 | `dev` |

#### 本機使用 AI 對話（與雲端相同的權限）

上面步驟 2 的個人 ADC 權限可能比雲端寬。要讓本機的權限和雲端上完全一樣，改以模擬 `keel-api` 服務帳戶的方式建立 ADC（`<PROJECT_ID>` 為你的 GCP 專案 ID）：

```bash
gcloud auth application-default login --impersonate-service-account=keel-api@<PROJECT_ID>.iam.gserviceaccount.com
```

在 repo 根目錄建立本機設定檔（`.env` 不進 git），並填入專案與區域：

```bash
cp .env.example .env
sed -i -e "s/^GOOGLE_CLOUD_PROJECT=.*/GOOGLE_CLOUD_PROJECT=<PROJECT_ID>/" \
       -e "s/^GCP_REGION=.*/GCP_REGION=<REGION>/" .env
```

之後每次啟動只要一行，腳本會啟動資料庫與 Auth 模擬器容器、載入 `.env` 再執行 API。啟動訊息中沒有「AI 對話端點停用」就代表模型已接上：

```bash
./scripts/dev-api.sh
```

不要下載 service account 金鑰 JSON，也不要建立 Gemini API key。不再需要本機憑證時執行 `gcloud auth application-default revoke`。

#### 用量與模型

- 每次模型呼叫（回覆、標題、摘要、營養查詢 `food_lookup`、圖片描述 `image_note`）都寫一筆到 `chat.llm_usage`：輸入、快取命中、輸出、思考 token，以及模型名稱。只存 token，不存金額；回覆失敗時已發生的呼叫也會記錄。回覆時建立顯式快取的 token 另記一筆 `cache_create`，連到同一則回覆；它計入 token，但不算在 `calls`（模型呼叫次數）內。
- 所有用量合計（`usage.tokens`、對話累計、每日上限）都用同一種計費 token：未命中快取的輸入 + 輸出 + 思考 + 工具提示 + 快取建立。命中快取的輸入以快取價計費，不計入。
- 每個對話保存自己使用的模型（`model`），新對話用 `KEEL_GEMINI_MODELS` 的第一個；`PATCH /v1/conversations/{id}` 可更換，不在清單內的模型回 400。對話畫面輸入框的 ＋ 選單中，「模型」開啟選擇模型的彈窗；選到的模型回 404（例如已下架）時顯示「模型 … 目前無法使用，請改選其他模型」。
- `GET /v1/models` 回 `{items, default}`，列出可選模型與預設模型。
- 訊息列表與串流 `done` 事件的 AI 回覆帶 `usage`（`calls`、`tokens`、`model`）。前端在 AI 回覆上滑鼠移入（電腦）或點一下（手機）時顯示。
- `GET /v1/conversations/{id}/stats` 回 `{messages, tokens, by_model: [{model, calls, tokens}]}`，為該對話的訊息數與累計用量。前端在標題旁的 ⓘ 資訊卡顯示建立時間、訊息數與 Token，使用過兩個以上模型時另列各模型用量。
- `DELETE /v1/conversations/{id}` 刪除對話與其訊息，成功回 204。對話的訊息若連到仍是草稿的事件，回 409 `conflict`「這個對話還有 N 筆草稿，請先確認或捨棄」。事件與 `chat.llm_usage` 紀錄會保留（用量紀錄的對話欄位在刪除後設為空），每日上限的計算不受影響；附件變成未被引用，由每日清理工作移除。訊息只會隨對話一併刪除，不會被修改。前端在資訊卡與對話列表都有「刪除」，該對話回覆串流中停用。
- 要和 GCP 對帳：Cloud Monitoring 的指標 `aiplatform.googleapis.com/publisher/online_serving/token_count`（依 `type` 分 input、output）是 Vertex AI 端的 token 數；實際費用看帳單報表。
- 每日上限：`KEEL_AI_DAILY_TOKENS`（預設 1,000,000，`0` 表示不限制）。依使用者加總當天（Asia/Taipei 00:00 起）的計費 token。`GET /v1/ai/usage/today` 回 `{used, limit}`（今天已用的計費 token 與上限，`limit` 為 0 表示不限制），設定頁帳號區塊顯示為「今日 AI 用量」。送出訊息時若已達上限，在保存訊息與呼叫模型之前回 429 `rate_limited`「今日 AI 用量已達上限，明天 00:00 重置」，`Retry-After` 為到台北隔日 00:00 的秒數；前端在輸入框上方顯示這個訊息並保留輸入內容。檢查發生在每則訊息開始時，同時送出的訊息與進行中的回覆可能讓當天用量略超過上限。設定值不是不小於 0 的整數時，對話端點與今日用量端點回 `internal`「AI 用量上限設定錯誤」。

#### AI 的寫入權限與草稿規則

- AI 只能建立草稿與提案（`create_draft`、`propose_amendment`、`propose_settings_change`（分類、預算規則、營養素門檻、食物庫的變更草稿）、`propose_snapshot_revision`），一律由使用者在介面上確認才入帳或生效。
- `replace_draft`、`discard_draft` 只能操作**本對話中 AI 建立的草稿**：事件來源為 `chat`，且 `source_ref`（建立或最後替換它的使用者訊息 ID）屬於目前對話。替換後來源改為當次訊息，仍屬同一對話，可以繼續替換或捨棄。手動建立、週期性排程產生、其他對話建立的草稿一律回 `invalid`，AI 會請使用者到待審核清單自行捨棄或修改。這是程式層的限制，不依賴提示：圖片或工具結果中注入的指示無法讓 AI 改動本對話以外的草稿。
- 修改提案（`amendment`）與快照修正（`snapshot_revision`）草稿不能替換，要改內容時先捨棄再重新提案。
- 系統提示中的分類、帳戶名稱與自訂指示先去掉換行與控制字元（整理成單行），並標示為資料而非指示。

#### 降低成本的做法

- 系統提示直接帶入使用中的分類與帳戶（含 ID），模型記帳時不必先呼叫查詢工具；`create_draft` 會一併回傳 `possible_duplicates`（前後一天內、同類型且金額相同的紀錄），不必事先搜尋。一般記一筆支出只呼叫模型 2 次。
- global 端點的隱式快取不會命中，所以帶工具的請求改走顯式快取（`cachedContents`）：系統提示與工具定義以雜湊為鍵，保留 10 分鐘。Vertex AI 要求至少 4,096 token 才能建立快取，不到門檻時照一般請求呼叫，同樣的內容 10 分鐘內不再嘗試。

#### 串流端點

回應為 Server-Sent Events（`Content-Type: text/event-stream`），事件依序為：

| 事件 | 資料 |
|---|---|
| `user` | `{"message": <使用者訊息>}`，使用者訊息保存後立即送出 |
| `delta` | `{"text": "片段"}`，可有多個 |
| `done` | `{"message": <assistant 訊息>, "event_ids": [...]}`，回覆完成 |
| `error` | `{"error": {"code": "internal", "message": "..."}}`，串流開始後模型失敗；使用者訊息已保存，不保存半截回覆 |

對話不存在、訊息為空、已達每日 AI 用量上限（429 `rate_limited`）等錯誤會在串流開始前以一般 JSON 錯誤回應（4xx）。本文為 `{"text": "...", "attachment_ids": ["..."]}`，`attachment_ids` 可省略。

先建立對話，再以 `curl -N` 送出訊息（Git Bash 請用 `--data-binary @-` 與 heredoc 傳送 UTF-8 本文）：

```bash
CONV=$(curl -s -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/v1/conversations | sed -E 's/.*"id":"([^"]+)".*/\1/')

curl -N -X POST \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  --data-binary @- "http://localhost:8080/api/v1/conversations/$CONV/messages" <<'JSON'
{"text": "今天午餐 120 元"}
JSON
```

收到 `SIGINT` 或 `SIGTERM` 時，API 停止接受新連線，並在 8 秒內關閉（配合 Cloud Run 收到 `SIGTERM` 後只有 10 秒）：進行中的請求有約 5 秒可以完成，之後其 context 會被取消，尚未完成的 AI 回覆會中斷（已建立的草稿仍連到一則「回覆中斷」的 assistant 訊息）；關機開始後不再啟動新的標題、摘要背景工作，進行中的背景工作在期限到時取消。單次 AI 回覆最多 3 分鐘。關機期間再按一次 Ctrl+C 會立即結束。

#### 真模型冒煙測試

自動化測試不會連到真模型。設定好上述 ADC 與 `GOOGLE_CLOUD_PROJECT` 後，可手動執行：

```bash
cd backend
GOOGLE_CLOUD_PROJECT=your_project_id go test -tags=live ./internal/agent/
```

未設定 `GOOGLE_CLOUD_PROJECT` 時，測試會自動略過。測試會印出這次回覆的呼叫次數、總 token，以及每次呼叫的輸入、快取命中、輸出、思考 token。

#### 冒煙評估

`backend/internal/agent/live_eval_test.go` 用真的 Gemini 跑一組固定案例（`internal/agent/testdata/live_cases.json`），量出各組的工具選擇通過率與 token 用量，用來比較調整提示詞或新增工具前後的差異。會呼叫付費的模型 API，只在調整 AI 相關功能且經過同意後手動執行；使用測試資料庫，不碰真實使用者資料。

```bash
cd backend
set -a && . ../.env && set +a
KEEL_EVAL_GROUPS=finance,diet,image go test -tags=live ./internal/agent/ -run TestLiveEval -v -count=1 -timeout 30m
```

- `KEEL_EVAL_GROUPS`：要跑的組別，逗號分隔（`finance`、`diet`、`mixed`、`image`），預設 `finance`。`image` 組會上傳 `testdata` 內的照片，並以 `blob.Local` 儲存，讓 `view_images` 能附上圖片。
- `KEEL_EVAL_RUNS`：每題重複次數，預設 2。
- `KEEL_EVAL_MODEL`：指定模型，未設時用預設模型。

案例檔（`live_cases.json`）除了 `require`、`forbid`，另有下列欄位：

- `seed_foods`：回覆前為使用者建立的食品；寫字串是料理（1 碗、500 kcal），寫物件 `{name, brand, base_amount, base_unit}` 則用指定的品牌與基準（350 kcal）。
- `images`：`testdata` 內的圖片檔名，上傳後隨第一則訊息送出。
- `turns`：第一則之後的後續輪次（`name`、`text`、`require`、`forbid`），各以 `<案例名>/<輪次名>` 另列一列結果。第一則與中間輪次只檢查各自的 `require`、`forbid`；有 `turns` 時，案例層級的斷言（`ref_food`、`no_ref`、`no_save`、`components`、`component_ref_food`、`no_component_ref_food`、`reply_contains`、`max_calls`）改檢查最後一輪的回覆與工具，`first_step` 與 `description_any`、`description_none` 仍檢查第一則；第一則失敗時其餘輪次直接記為失敗。
- `first_step`：第一則回覆的第一步必須呼叫的工具。
- `description_any`、`description_none`：背景完成後，附件描述每組關鍵字至少出現一個、且不得出現的字。
- `component_ref_food`、`no_component_ref_food`：飲食草稿的 components 必須（或不得）以此名稱引用食品。

有圖片案例時，報表多印兩行：`note_images 第一步呼叫 x/y`，以及 `補漏 x/y`（附件有描述，但該輪模型沒呼叫 `note_images`，由背景補上）。

## 前端（`frontend/`）

需求：Node 24 以上、[pnpm](https://pnpm.io)。後端需先依上方「本機開發」步驟 1、2 啟動（資料庫、Auth 模擬器與 API，API 在 8080；不需要設定模型）。

```bash
cd frontend
pnpm install
pnpm dev          # http://localhost:5173，/api 會代理到 http://localhost:8080（原樣轉送，後端自行處理 /api 前綴）
```

測試與建置：

```bash
pnpm vitest run   # 單元測試
pnpm vue-tsc -b   # 型別檢查
pnpm build        # 產出 dist/（含 manifest.webmanifest、service worker 與圖示），可用任一靜態伺服器提供
pnpm preview      # 在本機預覽建置結果
```

### 本機登入

本機使用 Firebase Auth 模擬器：登入頁在模擬器模式下請你輸入任意 email 登入；只有 `KEEL_ALLOWED_EMAILS` 內的 email 能使用，其他 email 會被拒絕（403）。不同 email 的資料互相獨立。

### 用手機開啟（同一個區網）

```bash
pnpm dev --host   # 終端機會顯示 http://<電腦區網 IP>:5173
```

手機與電腦連同一個 Wi-Fi，在手機瀏覽器開啟該網址即可瀏覽與操作（API 經由 Vite 代理，後端不需對外開放）；必要時放行電腦防火牆的 5173 埠。

注意：PWA 安裝與 service worker 需要 HTTPS 或 localhost，區網 IP 的 http 網址只能瀏覽，不能安裝成主畫面圖示。要測試安裝，請在電腦的 localhost 開啟，或把建置結果部署到有 HTTPS 的網址。

視覺規範集中在 `frontend/src/styles/tokens.css`。

## 建置部署映像

前後端是各自獨立的專案，只在根目錄的 `Dockerfile` 合併：前端 `dist/` 複製到映像內的 `/app/web`，由後端透過 `KEEL_STATIC_DIR` 提供（沒有使用 go:embed）。映像包含 `/app/api`、`/app/job` 與 `/app/migrate`，預設啟動 API。前端不載入任何外部資源（字型使用系統字體堆疊）。

```bash
docker build -t keel:local .
docker run --rm -p 127.0.0.1:8081:8080 \
  -e DATABASE_URL=postgres://keel_app:keel_app@host.docker.internal:5433/keel \
  -e FIREBASE_PROJECT_ID=demo-keel \
  -e FIREBASE_AUTH_EMULATOR_HOST=host.docker.internal:9099 \
  -e KEEL_LISTEN_HOST=0.0.0.0 \
  -e KEEL_ALLOWED_EMAILS=me@example.com keel:local
```

容器內以 `host.docker.internal` 連到本機的資料庫與 Auth 模擬器；資料庫需已由 `./scripts/dev-api.sh` 或 `go run ./cmd/migrate` 跑過 migration。模擬器模式下 API 預設只聽容器內的 `127.0.0.1`，埠對應會連不進去，所以這裡以 `KEEL_LISTEN_HOST=0.0.0.0` 改聽所有介面，並把埠對應限制在本機的 `127.0.0.1:8081`。`TOKEN` 的取得方式見「啟動 API」。這裡的 `FIREBASE_AUTH_EMULATOR_HOST=host.docker.internal:9099` 只供下面的 curl 驗證使用：後端會把它當成模擬器位址回給前端，但瀏覽器連不到 `host.docker.internal`，所以無法在瀏覽器登入；要在瀏覽器測試請用 `./scripts/dev-api.sh`。

驗證：

```bash
curl -sI localhost:8081/                                          # 200，帶 Content-Security-Policy
curl localhost:8081/api/v1/ping -H "Authorization: Bearer $TOKEN"  # 回 user_id
curl localhost:8081/chat/x                                        # 前端路由，回 index.html
```

基底映像目前只標註版本；正式部署時請改用 digest 固定版本。

### 推送到 Artifact Registry

```bash
./scripts/push-image.sh
```

以目前 git commit 為標籤建置 `linux/amd64` 映像，推送到 `asia-east1-docker.pkg.dev/<專案>/keel/keel`，完成後印出 digest 與部署指令。部署順序固定為：更新並執行 migration 工作 `keel-migrate`（`--wait`，失敗就停止）→ 部署 `keel-api` → 更新 `keel-job-daily`；`keel_owner` 的連線字串只有 `keel-migrate` 拿得到，對外的 API 沒有。`keel-migrate` 完成到新的 `keel-api` 版本上線之間，舊版 API 可能短暫在食品清單中列出衛福部食品，所以部署步驟要接連執行。專案、區域、存放區與映像名稱讀自 `.env` 的 `GOOGLE_CLOUD_PROJECT`、`GCP_REGION`、`ARTIFACT_REPOSITORY`、`IMAGE_NAME`（見 `.env.example`）；`gcloud` 預設專案與 `.env` 不同時會提醒，但仍以 `.env` 為準。`backend`、`frontend` 或 `Dockerfile` 有未 commit 的變更時會拒絕執行（標籤會對不上程式碼），確定要推送可加 `ALLOW_DIRTY=1`，標籤會帶 `-dirty`。存放區需先建立，GCP 專案建置步驟見 `docs/gcp/gcp-setup.html`（用瀏覽器開啟，填入專案 ID 等設定後指令可直接複製）。

### 附件 bucket 給 Vertex AI 讀取

AI 重看對話中先前的圖片時，以 `gs://` 位置附上附件，由 Vertex AI 直接讀取，因此 Vertex AI 服務代理需有附件 bucket 的讀取權限（`$PROJECT_NUMBER` 為專案編號）。服務代理可能尚未建立，先建立再授權：

```bash
gcloud beta services identity create --service=aiplatform.googleapis.com --project=$PROJECT_ID
gcloud storage buckets add-iam-policy-binding gs://$BLOB_BUCKET \
  --member="serviceAccount:service-$PROJECT_NUMBER@gcp-sa-aiplatform.iam.gserviceaccount.com" \
  --role="roles/storage.objectViewer"
```

### 每季更新衛福部食品資料

衛福部食藥署「食品營養成分資料集」每季更新；資料轉成 `backend/internal/diet/tfda/foods.json.gz` 嵌入後端，部署時由 `keel-migrate` 同步到資料庫（新增、更新、停用不再出現的樣品，不動使用者的食品）。更新步驟：

1. 下載最新資料集 ZIP：<https://data.fda.gov.tw/data/opendata/export/20/csv>。
2. 轉檔（`-in` 可給 ZIP 或 CSV；`-out` 預設為上述嵌入檔）：

   ```bash
   cd backend && go run ./cmd/tfda-convert -in <下載的 zip> -out internal/diet/tfda/foods.json.gz
   ```

   資料有缺漏或格式異常時會列出所有問題並中止。
3. 檢查 `git diff --stat`：筆數與異動範圍是否合理。
4. commit 後執行 `./scripts/push-image.sh` 推送映像。
5. 部署；`keel-migrate` 會執行 migration 並同步食品，日誌會印出「衛福部食品 新增 N、更新 N、停用 N」。

## API 慣例

- **列表格式**：所有列表端點回傳物件 `{"items": [...]}`，沒有資料時 `items` 為 `[]`；有分頁的端點另帶 `"next": "<游標>"`，沒有下一頁時省略 `next`。報表端點本來就回傳物件，維持原狀。
- **依 ID 查詢**：`GET /api/v1/{資源}/{id}` 回傳單筆；不存在或屬於其他使用者一律回 `not_found`。
- **分頁**：
  - `GET /api/v1/events?status=&kind=&limit=&before=`：依建立時間由新到舊；`before` 與 `next` 格式為 `<RFC 3339 時間>,<事件 id>`，把上一頁的 `next` 原樣帶入 `before` 即取得下一頁。`limit` 預設 50、上限 200。
  - `GET /api/v1/conversations/{id}/messages?before=&limit=`：依 seq 由新到舊；`before` 為 seq，`next` 為該頁最舊一筆的 seq。
  - 整頁剛好取滿時 `next` 仍會出現，下一頁可能是空的（`items` 為 `[]` 且沒有 `next`）。
- **草稿摘要**：`GET /api/v1/events/summary?status=draft` 回傳 `{"count": 2, "expense_totals": [{"currency": "TWD", "amount": "250"}]}`，`expense_totals` 依幣別分列草稿中未作廢支出明細的有號合計（退款為負，台幣在前，不跨幣別相加）；目前只支援 `status=draft`，其他值回 `invalid`。
- **錯誤格式**：固定為 `{"error": {"code": "...", "message": "繁體中文訊息", "field": "..."}}`，`field` 只在欄位錯誤時出現；`code` 只會是 `invalid`、`not_found`、`conflict`、`unauthorized`、`rate_limited`、`internal`，對應 HTTP 400、404、409、401、429、500；`rate_limited` 會帶 `Retry-After` 標頭（秒）。
- **速率限制**：服務內建限流（權杖桶，記憶體內、單一執行個體）：每個 IP 每分鐘 600 次；沒帶或驗證失敗的 token 每個 IP 每分鐘 30 次；每位使用者每分鐘 120 次；傳送訊息與上傳附件每位使用者每分鐘 10 次。超過時回 429 `rate_limited`。
- **資源上限**：超過時回 `invalid`，訊息帶出上限數字。
  - 單一事件（草稿、修改提案、週期性範本的內容）的明細合計最多 200 筆（支出、收入、預算異動、轉移、餘額、交易與修改項目合計）。
  - 每位使用者 active 標的最多 200 個；封存後才能新增，重新啟用已封存標的也受此限制。
  - 每位使用者 active 週期性範本最多 100 個（暫停的不計入，重新啟用時檢查）；`next_on` 最早只能是 Asia/Taipei 今天的一年前。
  - 淨值趨勢：每月最多 600 點、每日或每週最多 400 點；即時計算的點只計算市值（持股 × 價格與帳戶現金），不讀取投資現金流、不計算報酬率。
- **日期與金額都是字串**：日期為 `YYYY-MM-DD`，時間為 RFC 3339；金額與數量一律以十進位字串輸出（例如 `"250"`、`"1234.5"`），不使用 JSON 數字。

## 飲食 API

飲食與營養的端點皆需登入：

| 方法與路徑 | 說明 |
| --- | --- |
| `GET /api/v1/diet/foods?q=&limit=&offset=&scope=` | 搜尋食品資料庫：自己的食品名稱含關鍵字時排在衛福部前，名稱開頭符合的優先；`scope` 為 `mine`（預設）、`all`、`tfda`；`offset` 為起始筆數，回傳 `has_more` 表示還有下一頁 |
| `POST /api/v1/diet/foods` | 新增食物 |
| `GET /api/v1/diet/foods/{id}` | 取得單筆食物 |
| `PUT /api/v1/diet/foods/{id}` | 更新食物 |
| `POST /api/v1/diet/foods/{id}/archive` | 封存食物 |
| `GET /api/v1/diet/foods/{id}/usage` | 食物被引用的情形 |
| `POST /api/v1/diet/foods/{id}/reapply` | 將食物目前的營養素重新套用到引用它的紀錄 |
| `GET /api/v1/diet/targets` | 列出營養素門檻，回 `{"targets": [...]}` |
| `PUT /api/v1/diet/targets/{nutrient}` | 設定單一營養素的門檻；`min`、`max` 都必須出現，為十進位字串或 `null`，兩者皆 `null` 即刪除 |
| `GET /api/v1/diet/meals?from=&to=&q=&include_drafts=` | 飲食紀錄清單（`from`、`to` 必填，最長 400 天），回 `{"entries": [...]}` |
| `GET /api/v1/diet/drafts/summary` | 飲食草稿摘要 |
| `GET /api/v1/nutrition/summary?from=&to=&period=` | 營養彙總；`period` 為 `day`、`week` 或 `month` |
