# Keel

個人記帳、投資、淨值與飲食紀錄的 PWA。可以用對話記帳：AI 從文字或照片（發票、餐點）整理出草稿，由使用者在卡片上確認後才入帳。

## 功能

- **記帳**：支出、收入、轉帳與帳戶餘額，支援多幣別；支出可同時從現金帳戶扣款（確認時依最新餘額換算）；週期性範本自動產生草稿。
- **帳戶明細**：每個帳戶的快照歷史（日期、餘額、差額、來源），證券帳戶（帳戶模式）另列轉移；右上加號可手動更新餘額（增減或設定餘額，只記今天，持股模式的證券帳戶不適用）。帳戶在設定頁依類型分組，可拖拉自訂順序，總覽與各處選單都依這個順序。
- **總覽**：財務分為「預算執行」「資產負債」「投資組合」三個分頁，進入時停在預算執行，資產與投資要切換才看得到；預算可看本月或今年的撥入、支出與已用比例；投資組合依台股、美股分組逐檔列出持股（代號旁報酬率標籤、第二行損益）與現金列，已出清的標的可展開，點標的進標的頁；資產負債的走勢圖固定顯示。分頁與期間記在網址，從帳戶明細或標的頁返回會回到原分頁與捲動位置。切換分頁不重新查詢，回到總覽先顯示上次的數字再背景更新。
- **預算**：預算規則與預算餘額。
- **投資**：買賣交易、持股（標的頁有持股摘要，兩個以上帳戶時列各帳戶，交易紀錄標示買進、賣出或校正）、美股與台股收盤價、USD/TWD 匯率每日自動更新。
- **報表**：樞紐分析（換年度後展開中的類別子項會重新載入）、淨值趨勢與月底淨值快照；點儲存格可同時看各期長條圖與明細。
- **分類**：消費類型、收入類型與預算最多兩層，標籤只有一層；設定頁可拖拉自訂順序，報表與各處選單都依這個順序。
- **飲食**：餐點紀錄、可重複使用的食品資料庫（內建衛福部食品營養成分資料，可依來源篩選，網路查到的食品顯示查詢日期）、營養彙總與營養素門檻。AI 先查自己的食品資料庫，沒有才上網查，查到的食品在草稿卡片預設勾選存入。
- **AI 對話**：以 Gemini 解析文字與圖片，建立記帳或飲食草稿、提出修改提案、查詢與分析資料。每位使用者有每日用量上限。對話中的照片可以點開看大圖，多張時可左右切換。未送出的輸入依對話保存 24 小時，送出後切到其他頁面回覆也不會中斷。草稿卡片以項目為單位呈現，點項目開啟修改彈窗，可在彈窗內切換與新增項目並一次儲存；週期性範本以同一個彈窗編輯。對話輸入框與手動飲食表單的食品欄位可輸入 `@` 搜尋並引用食品資料庫的食品，引用的食品在草稿與紀錄中以 `food_id` 關聯。
- **批次修改**：在對話中說明條件（例如「消費類型是餐飲的都加上標籤 外食」），AI 篩出已入帳的支出並建立批次修改草稿，可一次改成同一個消費類型、加上或移除標籤，最多 1,000 筆。卡片逐列列出日期、商家、金額、目前的消費類型與標籤，可勾選要套用的列，確認後全部套用；已確認的卡片顯示每列的原本與改為。
- **手動紀錄**：紀錄頁可手動新增飲食與財務紀錄（不需 AI），送出即確認，不經草稿；財務可記現金帳戶之間的轉移，同時更新兩邊餘額。飲食紀錄（手動新增、修改與草稿彈窗）可在「營養素」與「明細」之間切換：明細模式把一份餐點記成多項（例如便當的各道菜），每項可從食品資料庫選或手動輸入，營養由明細加總。
- **未來日期的紀錄**：可以預先記錄日期在未來的支出、收入與飲食（含待確認的草稿），紀錄頁置頂並標示「預排」，到那天才計入統計與預算。

## 技術架構

| 層 | 技術 |
|---|---|
| 後端 | Go（模組化單體，`backend/`） |
| 資料庫 | PostgreSQL 18，以 Row-Level Security 隔離使用者資料 |
| 前端 | Vue 3 + Vite + TypeScript 的 PWA（`frontend/`） |
| 登入 | Firebase Auth（Google 登入）＋ email 允許名單 |
| AI | Vertex AI 上的 Gemini |
| 部署 | Cloud Run（API 與排程工作）、Cloud SQL、Cloud Storage |

## 快速開始

需求：Docker、Go、Node 24 以上與 [pnpm](https://pnpm.io)。指令以 Git Bash 執行。

```bash
cp .env.example .env     # 第一次執行；.env 不進 git
./scripts/dev-api.sh     # 啟動資料庫、Auth 模擬器，執行 migration 後啟動 API（:8080）
```

另開一個終端機啟動前端：

```bash
cd frontend
pnpm install
pnpm dev                 # http://localhost:5173
```

本機使用 Firebase Auth 模擬器，登入時輸入 `KEEL_ALLOWED_EMAILS` 內的 email（預設 `me@example.com`）即可。不設定 `GOOGLE_CLOUD_PROJECT` 也能使用，只是 AI 對話會停用。

## 測試

```bash
cd backend && go test ./...      # 需要資料庫已啟動
cd frontend && pnpm vitest run   # 單元測試
cd frontend && pnpm vue-tsc -b   # 型別檢查
```

## 環境變數

本機設定在根目錄的 `.env`（範本見 `.env.example`），正式環境的值設在 Cloud Run。

| 環境變數 | 說明 | 預設 |
|---|---|---|
| `DATABASE_URL` | API 與排程工作的連線字串，角色必須是受 RLS 約束的 `keel_app` | 無 |
| `MIGRATE_DATABASE_URL` | 只給 migration 程式（`cmd/migrate`）使用的連線字串（`keel_owner`） | 無 |
| `PORT` | API 埠 | `8080` |
| `KEEL_LISTEN_HOST` | 監聽位址；只在容器內使用模擬器時需要 | 模擬器模式 `127.0.0.1`，否則所有介面 |
| `KEEL_STATIC_DIR` | 前端建置輸出目錄；設定時一併提供前端 | 無（只提供 API） |
| `FIREBASE_PROJECT_ID` | Firebase 專案 ID；模擬器模式必須以 `demo-` 開頭 | 無 |
| `FIREBASE_AUTH_EMULATOR_HOST` | Auth 模擬器位址；在 Cloud Run 上設定時 API 拒絕啟動 | 無 |
| `KEEL_ALLOWED_EMAILS` | 允許使用的 email（逗號分隔），其他帳號回 403 | 無 |
| `KEEL_FIREBASE_API_KEY` | 前端登入用的 Firebase API 金鑰；模擬器模式可留空 | 無 |
| `KEEL_GOOGLE_CLIENT_ID` | Google 登入的網頁用戶端 ID；模擬器模式可留空 | 無 |
| `GOOGLE_CLOUD_PROJECT` | GCP 專案 ID；未設定時 AI 對話停用 | 無 |
| `GOOGLE_CLOUD_LOCATION` | Vertex AI 區域 | `global` |
| `KEEL_GEMINI_MODELS` | 可選的 Gemini 模型，逗號分隔，第一個為預設（標題與摘要也用它）；每項可寫成 `模型:等級` 指定回覆的思考深度（`minimal`、`low`、`medium`、`high`、`xhigh`），沒寫等級用模型的預設；格式錯誤時啟動失敗 | `gemini-3.5-flash-lite:medium` |
| `KEEL_AI_DAILY_TOKENS` | 每位使用者每天的 AI 計費 token 上限，`0` 表示不限制 | `1000000` |
| `KEEL_ENV` | Vertex AI 請求的 `env` 標籤（`prod`／`dev`），供 BigQuery 帳單匯出依環境拆分；真模型測試固定為 `test`；其他值啟動失敗 | `dev` |
| `BLOB_BUCKET` | 附件的 GCS 值區名稱（不含 `gs://`）；設定時優先於 `BLOB_DIR` | 無 |
| `BLOB_DIR` | 附件的本機目錄（相對於 `backend/`） | `./var/blobs` |
| `GCP_REGION` | `scripts/push-image.sh`、`scripts/deploy.sh` 推送與部署的區域 | `asia-east1` |
| `ARTIFACT_REPOSITORY` | `scripts/push-image.sh`、`scripts/deploy.sh` 的 Artifact Registry 存放區 | `keel` |
| `IMAGE_NAME` | `scripts/push-image.sh`、`scripts/deploy.sh` 的映像名稱 | `keel` |

測試專用的環境變數（`TEST_ADMIN_DATABASE_URL`、`STORAGE_EMULATOR_HOST`、`KEEL_EVAL_*`）見[開發指南](docs/development.md)。

## 文件

| 文件 | 內容 |
|---|---|
| [開發指南](docs/development.md) | 本機開發、登入與權杖、測試、真模型測試、建置映像 |
| [AI 對話](docs/ai.md) | AI 的寫入權限與草稿規則、用量與每日上限、快取、串流端點 |
| [維運](docs/operations.md) | 每日排程、價格與匯率、月底快照、附件清理、部署、衛福部資料更新 |
| [API](docs/api.md) | API 慣例、錯誤格式、速率限制、資源上限、飲食 API |
| [GCP 建置與部署](docs/gcp/gcp-setup.html) | GCP 專案從零建置到部署的完整步驟（用瀏覽器開啟） |

## 資料來源

- 食品營養成分：衛生福利部食品藥物管理署「食品營養成分資料集」，依[政府資料開放授權條款](https://data.gov.tw/license)使用。
- 台股收盤價：臺灣證券交易所 OpenAPI、證券櫃檯買賣中心 OpenAPI。
- 美股收盤價與 USD/TWD 匯率：Yahoo Finance（非官方端點）。

## 授權

程式碼以 [MIT License](LICENSE) 授權。內建的衛福部食品資料依上述政府資料開放授權條款使用，不在 MIT 授權範圍內。
