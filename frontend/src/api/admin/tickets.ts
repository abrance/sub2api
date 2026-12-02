/**
 * Admin Support Ticket API endpoints
 */

import { apiClient } from '../client'
import type {
  AdminTicket,
  AdminTicketDetail,
  AdminTicketStats,
  BasePaginationResponse,
  TicketCategory,
  TicketStatus
} from '@/types'

export interface AdminTicketListFilters {
  status?: TicketStatus | ''
  category?: TicketCategory | ''
  keyword?: string
  user_id?: number
}

export async function list(
  page = 1,
  pageSize = 20,
  filters?: AdminTicketListFilters
): Promise<BasePaginationResponse<AdminTicket>> {
  const { data } = await apiClient.get<BasePaginationResponse<AdminTicket>>('/admin/tickets', {
    params: { page, page_size: pageSize, ...filters }
  })
  return data
}

export async function getById(id: number): Promise<AdminTicketDetail> {
  const { data } = await apiClient.get<AdminTicketDetail>(`/admin/tickets/${id}`)
  return data
}

export async function stats(): Promise<AdminTicketStats> {
  const { data } = await apiClient.get<AdminTicketStats>('/admin/tickets/stats')
  return data
}

export interface AdminAppendRequest {
  body?: string
  is_internal?: boolean
  status?: TicketStatus
}

export async function appendMessage(id: number, request: AdminAppendRequest): Promise<AdminTicket> {
  const { data } = await apiClient.post<AdminTicket>(`/admin/tickets/${id}/messages`, request)
  return data
}

export async function updateStatus(id: number, status: TicketStatus): Promise<AdminTicket> {
  const { data } = await apiClient.patch<AdminTicket>(`/admin/tickets/${id}`, { status })
  return data
}

export const adminTicketsAPI = { list, getById, stats, appendMessage, updateStatus }

export default adminTicketsAPI