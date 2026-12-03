# 維運

## 每日排程工作

只有一個排程工作 `daily`，每天 07:30 與 15:30（Asia/Taipei）各執行一次，依序：

1. 週期性草稿：依範本產生到期的草稿
2. 美股收盤價與 USD/TWD 匯率
3. 台股收盤價
4. 月底淨值快照（見「月底淨值快照」）
5. 附件清理（見「附件清理」）

每個步驟都可以重複執行（草稿以唯一索引防重複、價格同日覆寫、快照已存在即略過）。某步驟失敗不會中斷後面的步驟，但工作以 1 結束；下一次執行就是自動重試。

每個步驟各有執行期限：週期性草稿 3 分鐘、美股與匯率 4 分鐘、台股 2 分鐘、月底快照 3 分鐘、附件清理 2 分鐘，合計 14 分鐘，小於 Cloud Run 工作的 15 分鐘逾時。步驟逾時只讓該步驟失敗（日誌記「步驟逾時」），後面的步驟照常以自己的期限執行。週期性草稿與美股在範本、代號之間檢查期限，逾時時停止並在日誌記錄尚未處理的數量（`remaining`）。

```bash
cd backend
DATABASE_URL=postgres://keel_app:keel_app@localhost:5433/keel go run ./cmd/job
```

要補跑任何步驟就再執行一次整個工作。可加上 `-today=YYYY-MM-DD` 指定「今天」（預設為 Asia/Taipei 的今天）。附件清理讀取與 API 相同的 `BLOB_BUCKET`／`BLOB_DIR`。工作與 API 一樣以 `keel_app` 連線並在啟動時檢查角色；查詢逾時預設放寬為 5 分鐘（連線字串的 `statement_timeout` 優先）。

## 價格與匯率

三個價格來源都不需要金鑰：美股收盤價與 USD/TWD 匯率來自 Yahoo Finance chart 端點，台股上市收盤價來自證交所 OpenAPI，上櫃（含債券 ETF）收盤價來自櫃買中心 OpenAPI。Yahoo Finance 為非官方端點，可能被限流（HTTP 429），失敗時會記為 `http_429`，下一次執行再補。台股來源只提供最新交易日，早上那次會補上前一交易日、下午那次補上當天。

只會抓有啟用標的的代號；美股每個代號從已存最新日期往前 7 天重抓（Yahoo 盤中會回傳未收盤的價格，重抓可修正），沒有資料時回溯 30 天。日誌只記錄寫入筆數，以及失敗的市場、代號與代碼。任一代號抓取失敗、台股代號不在證交所與櫃買中心任一回應中（記為 `missing`），或其中一個台股來源失敗（記為 `*`）時，工作會以 1 結束。

單一外部回應上限 32 MiB（目前最大的是櫃買中心全市場收盤行情，約 5 MiB），超過時該來源記為 `too_large`。台股與美股回應中單一列的日期或收盤價格式異常時，只略過該列並在日誌記錄來源與代號，其他代號照常寫入。

## 月底淨值快照

每日排程在抓完價格後補產生缺的月底淨值快照。

扣款快照（以差額記錄的餘額變動）的日期為確認當天，月底快照取「截止日以前最新一筆」時照此日期判定。

範圍是每位使用者淨值資料起點（最早一筆已入帳餘額）所在月的月底，到「今天」上個月的月底。已有快照的月份跳過；快照寫入後不再改寫。即時計算缺價格或匯率時不寫入（記為 deferred），下次執行再補，不算失敗。任一使用者失敗時以 1 結束。日誌只記錄筆數。

### 快照修正

快照寫入後不會自動改寫。月底前漏更新餘額、交易晚確認或價格事後更正時，在對話中請 AI 重算該月底快照：AI 呼叫 `propose_snapshot_revision` 產生 `kind=snapshot_revision` 的草稿，程式以目前已入帳的資料重算，草稿列出修正前、修正後與各帳戶差異；在草稿卡片按「確認更新」才改寫。

- 只有排程計算的快照可以修正；Excel 匯入的快照沒有明細，不能重算。
- 重算結果相同或缺價格、匯率時不產生草稿。
- 確認時再重算一次，與草稿不同（之後又有資料變動）或快照已被其他修正改寫時回 409，需重新產生。
- App 角色沒有快照的修改權限，改寫只經由資料庫函式 `analytics.apply_snapshot_revision`；修正前後保存在 `analytics.snapshot_revisions`。

## 附件清理

已被訊息引用的附件永遠保留（資料庫以 trigger 保證）。其餘的孤兒附件分三層清除：

- 上傳時寫入資料列失敗：立即刪除剛存的檔案。
- 使用者在預覽按 ✕，或上傳期間切換對話：前端呼叫 `DELETE /api/v1/attachments/{id}`（未引用 204、已引用 409、不存在 404）。
- 每日排程的附件清理步驟（寬限期 24 小時，保護剛上傳、還在輸入訊息的附件）：
  - 刪除建立超過 24 小時、未被任何訊息引用的附件（資料列與檔案）。
  - 刪除儲存區裡超過 24 小時、資料庫沒有對應資料列的檔案（含中止留下的 `.tmp-*`）。

**一個儲存區（值區或本機目錄）只給一個資料庫使用。**儲存區根目錄的 `keel-storage-owner` 記錄它屬於哪個資料庫，API 啟動時寫入（已存在時驗證）。不符時 API 拒絕啟動；排程跳過「無資料列檔案」的清理並以 1 結束，不會誤刪。在 Cloud Run 工作中（有 `CLOUD_RUN_JOB`）卻沒設 `BLOB_BUCKET` 時，清理步驟直接回報失敗。過期附件每批 500 筆分批刪除。附件依使用者分資料夾：GCS 為 `attachments/<user_id>/<uuid>`，本機為 `BLOB_DIR/<user_id>/<uuid>`；清理只看 GCS 的 `attachments/` 前綴（含其下所有資料夾），前綴下沒有資料列的物件超過 24 小時即刪除。要刪除某個使用者的所有附件檔案，可刪除整個 `attachments/<user_id>/`。本機要測 GCS 時另建開發用值區，不要指向正式值區。

日誌只記錄筆數：`cleanup: stale_rows=<n> orphan_objects=<n> failed=<n>`。

## 推送映像與部署

```bash
./scripts/push-image.sh
./scripts/deploy.sh
```

`push-image.sh` 以目前 git commit 為標籤建置 `linux/amd64` 映像，推送到 `asia-east1-docker.pkg.dev/<專案>/keel/keel`，完成後印出 digest 與部署指令。`deploy.sh [標籤] [-y]` 部署已推送的映像，標籤省略時用目前的 git commit；映像不存在時會提示先推送，執行前要輸入 `y` 確認（`-y` 略過）。部署順序固定為：更新並執行 migration 工作 `keel-migrate`（`--wait`，失敗就停止）→ 部署 `keel-api`（帶 `KEEL_ENV=prod`）→ 把 `live` 標記移到新映像 → 更新 `keel-job-daily`，任一步失敗就停止，每一步都可以重複執行，修正後重跑即可；`keel_owner` 的連線字串只有 `keel-migrate` 拿得到，對外的 API 沒有。`keel-migrate` 完成到新的 `keel-api` 版本上線之間，舊版 API 可能短暫在食品清單中列出衛福部食品，所以部署步驟要接連執行。兩支腳本的專案、區域、存放區與映像名稱讀自 `.env` 的 `GOOGLE_CLOUD_PROJECT`、`GCP_REGION`、`ARTIFACT_REPOSITORY`、`IMAGE_NAME`（見 `.env.example`）；`gcloud` 預設專案與 `.env` 不同時會提醒，但仍以 `.env` 為準。`backend`、`frontend` 或 `Dockerfile` 有未 commit 的變更時會拒絕執行（標籤會對不上程式碼），確定要推送可加 `ALLOW_DIRTY=1`，標籤會帶 `-dirty`。存放區設有清理政策，只保留最新推送的 3 個映像與標記 `live` 的線上映像，其餘大約每天清除一次，Cloud Run 可回滾的範圍就是這幾版。「最新 3 個」只看推送時間，所以 `deploy.sh` 部署後會移動 `live` 標記；不經腳本手動部署時也要移動，否則連續推送未部署的映像時，線上映像會被刪掉。存放區需先建立，GCP 專案建置步驟見 `docs/gcp/gcp-setup.html`（用瀏覽器開啟，填入專案 ID 等設定後指令可直接複製）。

## 每季更新衛福部食品資料

衛福部食藥署「食品營養成分資料集」每季更新；資料轉成 `backend/internal/diet/tfda/foods.json.gz` 嵌入後端，部署時由 `keel-migrate` 同步到資料庫（新增、更新、停用不再出現的樣品，不動使用者的食品）。更新步驟：

1. 下載最新資料集 ZIP：<https://data.fda.gov.tw/data/opendata/export/20/csv>。
2. 轉檔（`-in` 可給 ZIP 或 CSV；`-out` 預設為上述嵌入檔）：

   ```bash
   cd backend && go run ./cmd/tfda-convert -in <下載的 zip> -out internal/diet/tfda/foods.json.gz
   ```

   資料有缺漏或格式異常時會列出所有問題並中止。
3. 檢查 `git diff --stat`：筆數與異動範圍是否合理。
4. commit 後執行 `./scripts/push-image.sh` 推送映像。
5. 執行 `./scripts/deploy.sh` 部署；`keel-migrate` 會執行 migration 並同步食品，日誌會印出「衛福部食品 新增 N、更新 N、停用 N」。
