# keel 專案說明

## 工作流程

- 待辦與順序在 `docs/superpowers/TODO.md`，開始新工作前先讀。
- 每項先寫規格，討論定案後再實作。規格要列出狀態組合（載入中、多條件同時成立、忙碌、幣別）當驗收條件。
- 審查發現的問題在同一分支修完、修正再審到乾淨才合併，不列成「暫緩小問題」。
- 規格與計畫放在 `docs/superpowers/`，這個資料夾已 gitignore，不 commit。
- 本機 `main` 沒有設定追蹤的遠端分支。

## 設計原則

- 對話的結果一律以「草稿 → 使用者在卡片確認」收尾，新的 AI 寫入能力都做成草稿種類（`events.Module`），不另做提案機制。
- 食品資料庫是可重複使用的營養模板；飲食紀錄的關聯只看 `food_id`，同名紀錄彼此無關，可以同時存在引用與未引用、營養不同的同名紀錄。
- 餐別（早餐、午餐、晚餐、點心）固定四種，只是列表顯示的標籤，不參與彙總、門檻或報表；之後若要依餐別統計再規劃管理。

## 維護注意

- 說明文件要與程式連動，在同一個分支更新：
  - `README.md`：功能、技術架構、快速開始、環境變數表、資料來源。
  - `docs/development.md`：本機開發、登入與權杖、測試、真模型測試、建置映像。
  - `docs/ai.md`：AI 工具權限、草稿規則、用量與上限、快取、串流事件。
  - `docs/operations.md`：每日排程、價格來源、月底快照、附件清理、部署、衛福部資料更新。
  - `docs/api.md`：API 慣例、錯誤格式、速率限制、資源上限、端點清單。
- `docs/gcp/gcp-setup.html` 是 GCP 建置與部署的完整步驟，要與規格連動：規格新增或修改環境變數、GCP 資源、IAM 權限、部署步驟或維運操作（例如帳單查詢）時，同一個分支更新這份 HTML 的指令版與主控台版。新增環境變數時，同時檢查 `.env.example`、README 的環境變數表與 `scripts/lib/gcp-env.sh`。

- 新增 migration 時，`tools/excel-import/config.go` 的 `ExpectedMigration` 要改成最新的 migration 編號。`tools/excel-import/` 已 gitignore，修改只在本機。
- 衛福部資料每季更新：下載 CSV → `go run ./cmd/tfda-convert` → 檢查 diff → commit → 部署（步驟見 `docs/operations.md`）。
- 升級 vite-plugin-pwa 時，devDependency `workbox-window`、`workbox-precaching`、`workbox-core` 的版本要與它使用的 workbox-build 一致。
- `frontend/package.json` 的 `pnpm.overrides` 用來把有 Dependabot 警示的間接依賴拉到修正版。升級 firebase、vite-plugin-pwa、@vue/test-utils 等上游套件後，用 `pnpm why <套件>` 確認上游已自帶修正版，就移除對應的覆寫。
