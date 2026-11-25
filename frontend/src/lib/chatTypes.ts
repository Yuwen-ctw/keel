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

// 一則 AI 回覆的模型用量；cost_usd 為估算的美金金額，模型沒有價格時為 null
export interface MessageUsage {
  calls: number
  tokens: number
  cost_usd: number | null
}

export interface Conversation {
  id: string
  title: string
  summary?: string
  archived: boolean
  created_at: string
  last_active_at: string
}
