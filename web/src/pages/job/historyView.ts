import { useSearchParams } from 'react-router'

export type HistoryView = 'runs' | 'changes'

/** Which history the job's page shows: its runs, or the changes of its definition (?view=changes). */
export function useHistoryView(): [HistoryView, (view: HistoryView) => void] {
  const [params, setParams] = useSearchParams()
  const view: HistoryView = params.get('view') === 'changes' ? 'changes' : 'runs'
  const set = (next: HistoryView) => {
    const p = new URLSearchParams(params)
    if (next === 'changes') p.set('view', 'changes')
    else p.delete('view')
    p.delete('changes_page')
    setParams(p, { replace: true, preventScrollReset: true })
  }
  return [view, set]
}
