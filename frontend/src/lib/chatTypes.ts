export interface Message {
  id: string
  conversation_id: string
  seq: number
  role: 'user' | 'assistant' | string
  content: string
  attachment_ids: string[]
  event_ids: string[]
  created_at: string
}

export interface Conversation {
  id: string
  title: string
  summary?: string
  archived: boolean
  created_at: string
  last_active_at: string
}
