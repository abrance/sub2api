/**
 * Support Ticket API endpoints (user side)
 */

import { apiClient } from './client'
import type {
  BasePaginationResponse,
  Ticket,
  TicketCategory,
  TicketDetail,
  TicketStatus
} from '@/types'

export interface TicketListFilters {
  status?: TicketStatus | ''
}

export async function list(
  page = 1,
  pageSize = 20,
  filters?: TicketListFilters
): Promise<BasePaginationResponse<Ticket>> {
  const { data } = await apiClient.get<BasePaginationResponse<Ticket>>('/tickets', {
    params: { page, page_size: pageSize, ...filters }
  })
  return data
}

export async function getById(id: number): Promise<TicketDetail> {
  const { data } = await apiClient.get<TicketDetail>(`/tickets/${id}`)
  return data
}

export interface CreateTicketRequest {
  subject: string
  category: TicketCategory
  content: string
  api_key_id?: number
}

export async function create(request: CreateTicketRequest): Promise<Ticket> {
  const { data } = await apiClient.post<Ticket>('/tickets', request)
  return data
}

export async function appendMessage(id: number, body: string): Promise<Ticket> {
  const { data } = await apiClient.post<Ticket>(`/tickets/${id}/messages`, { body })
  return data
}

export async function close(id: number): Promise<Ticket> {
  const { data } = await apiClient.post<Ticket>(`/tickets/${id}/close`)
  return data
}

export async function getUnreadCount(): Promise<number> {
  const { data } = await apiClient.get<{ count: number }>('/tickets/unread-count')
  return data.count
}

export const ticketsAPI = { list, getById, create, appendMessage, close, getUnreadCount }

export default ticketsAPI