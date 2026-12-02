import { beforeEach, describe, expect, it, vi } from 'vitest'

const { get, post, patch } = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  patch: vi.fn(),
}))

vi.mock('@/api/client', () => ({
  apiClient: { get, post, patch },
}))

import ticketsAPI from '@/api/tickets'
import adminTicketsAPI from '@/api/admin/tickets'

describe('ticket API request shapes', () => {
  beforeEach(() => {
    get.mockReset()
    post.mockReset()
    patch.mockReset()
  })

  it('lists user tickets with pagination and status filter', async () => {
    get.mockResolvedValue({ data: { items: [], total: 0, page: 2, page_size: 10, pages: 0 } })

    await ticketsAPI.list(2, 10, { status: 'open' })

    expect(get).toHaveBeenCalledWith('/tickets', {
      params: { page: 2, page_size: 10, status: 'open' },
    })
  })

  it('omits api_key_id when the user does not pick a key', async () => {
    post.mockResolvedValue({ data: { id: 1 } })

    await ticketsAPI.create({ subject: 's', category: 'other', content: 'c' })

    expect(post).toHaveBeenCalledWith('/tickets', { subject: 's', category: 'other', content: 'c' })
  })

  it('unwraps the unread count envelope', async () => {
    get.mockResolvedValue({ data: { count: 3 } })

    await expect(ticketsAPI.getUnreadCount()).resolves.toBe(3)
    expect(get).toHaveBeenCalledWith('/tickets/unread-count')
  })

  it('sends internal notes to the admin message endpoint', async () => {
    post.mockResolvedValue({ data: { id: 5 } })

    await adminTicketsAPI.appendMessage(5, { body: 'note', is_internal: true })

    expect(post).toHaveBeenCalledWith('/admin/tickets/5/messages', {
      body: 'note',
      is_internal: true,
    })
  })

  it('uses PATCH for status-only transitions', async () => {
    patch.mockResolvedValue({ data: { id: 5, status: 'resolved' } })

    await adminTicketsAPI.updateStatus(5, 'resolved')

    expect(patch).toHaveBeenCalledWith('/admin/tickets/5', { status: 'resolved' })
  })

  it('passes admin filters through to the query string', async () => {
    get.mockResolvedValue({ data: { items: [], total: 0, page: 1, page_size: 20, pages: 0 } })

    await adminTicketsAPI.list(1, 20, { status: '', category: '', keyword: '' })

    expect(get).toHaveBeenCalledWith('/admin/tickets', {
      params: { page: 1, page_size: 20, status: '', category: '', keyword: '' },
    })
  })
})