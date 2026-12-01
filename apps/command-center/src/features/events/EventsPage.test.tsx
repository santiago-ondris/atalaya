import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { EventSummary } from '../../api'
import { EventsPage } from './EventsPage'

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

function event(id: string, application: string, message: string): EventSummary {
  return {
    id,
    error_group_id: `group-${id}`,
    source_event_id: id,
    application,
    component: 'frontend',
    environment: 'production',
    error_type: 'TypeError',
    message,
    occurred_at: '2026-11-30T12:00:00Z',
    ingested_at: '2026-11-30T12:00:01Z',
    severity: 'high',
    state: 'actionable',
    occurrence_count: 1,
  }
}

// fetch de prueba que respeta AbortSignal como el real: la respuesta del pedido
// sin filtro llega tarde, la del filtro farmami llega enseguida.
function slowThenFastFetch() {
  return vi.fn((url: string, init?: RequestInit) => {
    const filtered = url.includes('application=farmami')
    const body = filtered
      ? [event('new', 'farmami', 'evento de farmami')]
      : [event('old', 'prensap', 'evento viejo de prensap')]
    return new Promise<Response>((resolve, reject) => {
      const timer = setTimeout(
        () =>
          resolve(
            new Response(
              JSON.stringify({ events: body, total: 1, limit: 20, offset: 0 }),
              {
                status: 200,
              },
            ),
          ),
        filtered ? 10 : 200,
      )
      init?.signal?.addEventListener('abort', () => {
        clearTimeout(timer)
        reject(new DOMException('aborted', 'AbortError'))
      })
    })
  })
}

describe('EventsPage', () => {
  it('no muestra la respuesta tardía de un filtro anterior', async () => {
    vi.useFakeTimers()
    const fetchMock = slowThenFastFetch()
    vi.stubGlobal('fetch', fetchMock)

    render(
      <MemoryRouter>
        <EventsPage onSelectEvent={() => {}} />
      </MemoryRouter>,
    )
    fireEvent.change(screen.getByLabelText('Aplicación'), {
      target: { value: 'farmami' },
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(500)
    })

    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(screen.getByText('evento de farmami')).toBeInTheDocument()
    expect(screen.queryByText('evento viejo de prensap')).not.toBeInTheDocument()
    expect(
      screen.queryByText('No se pudo consultar la bitácora.'),
    ).not.toBeInTheDocument()
  })
})
