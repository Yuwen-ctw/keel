# 開發指南

本機開發、測試與建置映像的步驟。環境變數總表見 [README](../README.md#環境變數)。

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

後端使用實驗性的 `encoding/json/v2`，建置與測試都需要 `GOEXPERIMENT=jsonv2`。`./scripts/dev-api.sh` 與 Dockerfile 已設定；直接執行 `go` 指令時，先一次性設定到 Go 環境（之後不需再加前綴）：

```bash
go env -w GOEXPERIMENT=jsonv2
```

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

### 啟動看門狗

`frontend/src/bootWatchdog.js` 是啟動看門狗，不依賴主程式，也不依賴任何外部檔案。建置時，`vite.config.ts` 的外掛會把它內嵌進 `index.html` 的 `<!--keel-boot-watchdog-->` 佔位註解，位置在所有樣式表與腳本之前。

- 這樣設計的原因：外部檔案會和主程式一起卡在 service worker 或網路，內嵌的腳本在解析到它時就會執行。
- CSP 放行方式：後端 `server.Site` 啟動時讀取 `index.html`，把不帶屬性的 `<script>` 內容算成 SHA-256，加進 `script-src`。
- 撰寫限制：
  - 樣式一律用 CSSOM（`element.style`）設定，CSP 的 `style-src` 不會擋。
  - 內容（含註解）不可出現 script 的結束標籤，否則建置失敗。

主程式透過 `src/lib/boot.ts` 回報啟動階段：

| 階段 | 畫面名稱 | 開始時機 |
|------|----------|----------|
| `script` | 載入程式 | 看門狗執行時（解析到 `index.html` 的內嵌腳本） |
| `auth-config` | 取得登入設定 | `main.ts` 開始執行時 |
| `auth-restore` | 還原登入狀態 | `lib/auth.ts` 取得 `/api/v1/auth/config` 後 |
| `route` | 載入頁面 | 第一次收到 `onAuthStateChanged` 時 |

第一次導覽成功時看門狗結束，導向登入頁也算成功。如果第一次導覽時頁面檔案載入失敗，改由修復畫面（`lib/chunkRecovery`）處理，看門狗同樣結束。

以下情況會顯示看門狗畫面：
- 8 秒內沒有結束。
- 結束前發生以下錯誤時，會立即顯示並改用「啟動時發生錯誤」標題：
  - 這個網站自己的腳本載入失敗或拋出錯誤（瀏覽器延伸功能等其他來源的錯誤不算）。
  - 未處理的 Promise 拒絕。
  - 第一次導覽的錯誤。頁面檔案載入失敗除外：它會先自動重載一次，仍然失敗時改由修復畫面處理。

顯示前，看門狗會先移除 `index.html` 本身還沒載完的樣式表，因為瀏覽器在樣式表載完前不會畫出畫面。之後主程式才完成時，這些樣式表會放回原位。

主程式之後才插入的樣式表不會移除。Vite 動態匯入路由時插入的 `<link>` 要等它的 `load` 事件，下載中被移除時路由會永遠卡住。看門狗以文件解析完成當下的樣式表為準。

畫面會列出以下資訊：
- 卡住的步驟
- 已等待秒數
- 版本（主程式檔名的雜湊）
- 錯誤訊息
- 網路狀態
- Service worker：頁面是否由 service worker 控制，值為「控制中」「未控制」或「不支援」。
- 未完成的檔案：頁面上的腳本、樣式表、預先載入檔案中還沒載完的路徑。樣式表看 `sheet`，其他檔案看 Resource Timing 有沒有記錄。

判讀方式：
- 「未控制」且有未完成的檔案：卡在網路。
- 「控制中」且有未完成的檔案：卡在 service worker。

畫面提供以下按鈕：

- **重新載入**：重新整理頁面。
- **修復並重新載入**（次要按鈕）：註銷 service worker、刪除所有 Cache Storage，寫入與 `lib/chunkRecovery` 相同的已修復記號後重新載入。
  - 卡住的 service worker 可能永遠不回應，所以最多等 5 秒就照樣重新載入。
  - 按下後按鈕停用，不會重複執行。
  - 離線且卡在「載入程式」時不顯示，因為清掉快取會讓 App 無法離線使用。
- **清除登入資料**：只在卡在「還原登入狀態」時顯示。刪除 IndexedDB `firebaseLocalStorageDb` 後前往 `/login`；刪除被擋住或 3 秒內沒有完成時照樣前往。

### Service worker

`frontend/src/sw.ts` 是自訂的 service worker（vite-plugin-pwa 的 `injectManifest`）。

- 預先快取建置產物與 `includeAssets`。
- 導覽一律回傳快取的 `index.html`。
- 查快取超過 3 秒沒回應、拋錯或查不到時，改從網路取（規則在 `src/lib/swRespond.ts`）。
- 不在預先快取清單的請求（例如 `/api/*`）不處理，交給瀏覽器。
- 收到 `SKIP_WAITING` 訊息時新版接管（`lib/appUpdate`）。

如果 service worker 程序整個卡死，它自己的逾時不會觸發，只能靠看門狗畫面修復。

在本機模擬卡住：

1. 停掉後端，改在 8080 執行一個收到請求但不回應的服務：

   ```bash
   node -e "require('http').createServer(() => {}).listen(8080)"
   ```

2. 用 `pnpm build && pnpm preview` 開啟網頁，約 8 秒後會顯示「取得登入設定」。

不要用封鎖請求或停掉後端來模擬：請求會立即失敗，路由守衛照常導向登入頁，不會卡住。

要模擬檔案卡住（停在「載入程式」），可以寫一個靜態伺服器提供 `dist/`，對 `/assets/*.css` 與 `/assets/index-*.js` 的請求不回應。這時「未完成的檔案」會列出這些路徑。注意 `pnpm preview` 不送 CSP，要驗證內嵌腳本的雜湊，需要用正式後端或自行送出 CSP 標頭。

視覺規範集中在 `frontend/src/styles/tokens.css`。

## AI 對話（真模型）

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

   啟動訊息中沒有「AI 對話端點停用」即表示模型已接上。AI 相關環境變數見 [README](../README.md#環境變數)，功能說明見 [AI 對話](ai.md)。

### 本機使用 AI 對話（與雲端相同的權限）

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

### 冒煙評估

自動化測試不會連到真模型。真模型測試用 `live` build tag，一般的 `go test ./...` 不會編譯；需要先設定好上述 ADC 與 `GOOGLE_CLOUD_PROJECT`，未設定時自動略過。

`backend/internal/agent/live_eval_test.go` 用真的 Gemini 跑一組固定案例（`internal/agent/testdata/live_cases.json`），量出各組的工具選擇通過率與 token 用量，用來比較調整提示詞或新增工具前後的差異。每一輪回覆都要帶回用量（呼叫次數、token），缺少時該輪不通過。會呼叫付費的模型 API，只在調整 AI 相關功能且經過同意後手動執行；使用測試資料庫，不碰真實使用者資料。每次執行都用新的種子使用者，系統提示不同，各自建立一個顯式快取；這個快取在該次執行結束時刪除（測試中途失敗時於結束時刪除），不會閒置到 10 分鐘到期才停止計算儲存費。跑完可以用 `cachedContents` 清單確認沒有殘留：`curl -H "Authorization: Bearer $(gcloud auth print-access-token)" "https://aiplatform.googleapis.com/v1/projects/$GOOGLE_CLOUD_PROJECT/locations/global/cachedContents"` 應回傳 `{}`。

```bash
cd backend
set -a && . ../.env && set +a
KEEL_EVAL_GROUPS=finance,diet,image go test -tags=live ./internal/agent/ -run TestLiveEval -v -count=1 -timeout 30m
```

- `KEEL_EVAL_GROUPS`：要跑的組別，逗號分隔（`finance`、`diet`、`mixed`、`image`、`scope`），預設 `finance`。`scope` 組檢查使用範圍：無關要求、夾帶無關要求、詢問 App 用法、理財常識。`image` 組會上傳 `testdata` 內的照片，並以 `blob.Local` 儲存，讓 `view_images` 能附上圖片。
- `KEEL_EVAL_CASES`：只跑這些案例（`name`，逗號分隔），仍須屬於 `KEEL_EVAL_GROUPS` 的組別；名稱不存在時直接失敗。未設定時跑組內全部。
- `KEEL_EVAL_RUNS`：每題重複次數，預設 2。
- `KEEL_EVAL_MODEL`：指定模型，可寫成 `模型:等級`（例如 `gemini-3.5-flash-lite:medium`，格式同 `KEEL_GEMINI_MODELS` 的單項）；未設定時用 `KEEL_GEMINI_MODELS` 的第一項。報表開頭印出模型與思考等級，token 明細含思考 token，用來比較不同等級的通過率與成本。

案例檔（`live_cases.json`）除了 `require`、`forbid`，另有下列欄位：

- `seed_foods`：回覆前為使用者建立的食品；寫字串是料理（1 碗、500 kcal），寫物件 `{name, brand, base_amount, base_unit}` 則用指定的品牌與基準（350 kcal）。
- `instructions`：回覆前為使用者建立的自訂分析指示（例如生熟比例）。
- `images`：`testdata` 內的圖片檔名，上傳後隨第一則訊息送出。
- `turns`：第一則之後的後續輪次（`name`、`text`、`require`、`forbid`），各以 `<案例名>/<輪次名>` 另列一列結果。輪次另可設定：
  - `require_any`：至少呼叫其中一個工具。
  - `discard_before`：送出前以使用者身分捨棄上一輪建立、仍是草稿的事件（等同在卡片上按捨棄）；`true` 捨棄全部，字串只捨棄內容含這個字的草稿。
  - `args_contain`、`args_not_contain`：格式同案例層級（見下方），只檢查這一輪的工具參數。
  - `energy_decrease`：這一輪結束後，使用者仍是草稿的飲食草稿熱量合計要比送出前少。用來確認更正真的改了草稿，而不是原樣替換。

  第一則與中間輪次只檢查各自的 `require`、`require_any`、`forbid` 與輪次的參數條件；有 `turns` 時，案例層級的斷言（`ref_food`、`no_ref`、`no_save`、`components`、`component_ref_food`、`no_component_ref_food`、`component_qty`、`protein_range`、`reply_contains`、`reply_not_contains`、`no_tools`、`max_calls`）改檢查最後一輪的回覆與工具，`first_step`、`min_entries` 與 `description_any`、`description_none` 仍檢查第一則（後續輪次可能合併或刪減紀錄，筆數要看第一次的辨識結果）；第一則失敗時其餘輪次直接記為失敗。
- `first_step`：第一則回覆的第一步必須呼叫的工具。
- `first_reply_contains`：第一則回覆文字要包含每個字串；有 `turns` 時也只檢查第一則（例如照片估算的依據）。
- `no_tools`：這則回覆不得呼叫任何工具。
- `reply_not_contains`：回覆文字不得包含任一字串。
- `description_any`、`description_none`：背景完成後，附件描述每組關鍵字至少出現一個、且不得出現的字。
- `component_ref_food`、`no_component_ref_food`：飲食草稿的 components 必須（或不得）以此名稱引用食品。
- `component_qty`：食材名稱對應 `[最小, 最大]` 克數，例如 `{"雞": [145, 155]}`。名稱或引用食品名含這個字、帶用量的 component（或沒有拆解的紀錄）至少一筆單位是 `g` 且用量在範圍內。模型自行估算整道料理時紀錄沒有用量，這時略過檢查並在報表記一行。
- `protein_range`：飲食草稿的蛋白質合計（g）要在 `[最小, 最大]` 內。用來確認生熟換算：模型常自行估算營養而不給用量，所以換算是否正確要看營養。
- `component_qty`、`protein_range` 都要寫成兩個值、最小不大於最大，否則載入案例時直接失敗。
- `args_contain`、`args_not_contain`：工具名稱對應字串清單。這則回覆中該工具至少一次呼叫的參數（JSON）要包含每個字串；任何一次呼叫的參數都不得包含另一組字串。例如 `{"propose_settings_change": ["food_update"]}`。模型送出的參數是記錄代號，比對時另附上代號換回 UUID 的版本，所以字串寫代號或 UUID 都能比對。

有圖片案例時，報表多印兩行：`note_images 第一步呼叫 x/y`，以及 `補漏 x/y`（附件有描述，但該輪模型沒呼叫 `note_images`，由背景補上）。

有輪次呼叫 `replace_draft` 時，報表印出 `replace_draft 第一次成功 x/y`：分母是有呼叫的輪次數，分子是其中第一次呼叫就成功的輪次數。有工具回傳錯誤時，報表最後列出「次數 工具 案例：錯誤內容」，相同工具與內容的錯誤合併計數，依次數由多到少排列。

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

