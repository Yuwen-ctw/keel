export interface Message {
  id: string
  conversation_id: string
  seq: number
  role: 'user' | 'assistant' | string
  content: string
  attachment_ids: string[]
  event_ids: string[]
  created_at: string
  usage?: MessageUsage // 只有 AI 回覆才有
}

// 一則 AI 回覆的模型用量；系統只記錄 token，不換算金額
export interface MessageUsage {
  calls: number
  tokens: number
  model: string
}

// GET /v1/models：可選的模型與預設模型
export interface ModelList {
  items: string[]
  default: string
}

// GET /v1/conversations/{id}/stats：訊息數、累計 token 與依模型的明細
export interface ConversationStats {
  messages: number
  tokens: number
  by_model: { model: string; calls: number; tokens: number }[]
}

export interface Conversation {
  id: string
  title: string
  summary?: string
  model: string
  created_at: string
  last_active_at: string
}
