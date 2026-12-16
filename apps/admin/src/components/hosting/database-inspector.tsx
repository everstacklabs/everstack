import { useEffect, useState } from 'react'
import { SkelBlock } from '@everstack/ui/rows'
import { replayBlock } from '@/lib/replay-privacy'
import { inspectDatabase, type AppDatabase, type DatabaseInspection, type DatabaseSample } from '@/server/app-services'
import { Retry } from './detail-parts'

// A selection lives only as long as its mounted table or key. Changing a
// selection unmounts the old result synchronously and aborts its request.
function Sample({ id, request, children }: {
  id: string; request: DatabaseInspection; children: (data: DatabaseSample) => React.ReactNode
}) {
  const [data, setData] = useState<DatabaseSample>()
  const [error, setError] = useState(false)
  const [attempt, setAttempt] = useState(0)
  const body = JSON.stringify(request)
  useEffect(() => {
    const controller = new AbortController()
    const { signal } = controller
    void inspectDatabase(id, JSON.parse(body), signal).then(
      (value) => { if (!signal.aborted) setData(value) },
      () => { if (!signal.aborted) setError(true) },
    )
    return () => controller.abort()
  }, [id, body, attempt])
  if (error) return (
    <Retry onRetry={() => { setError(false); setAttempt(attempt + 1) }}>Couldn’t read this sample.</Retry>
  )
  if (!data) return <div role="status" aria-label="Loading data"><SkelBlock className="h-60 rounded-[11px]" /></div>
  return children(data)
}

function Rows({ data, redis = false }: { data: DatabaseSample; redis?: boolean }) {
  return (
    <>
      <div className="hd-scroll hd-box" role="region" aria-label="Read-only data" tabIndex={0}>
        <table className="hd-table hd-sample">
          <thead>
            <tr>{data.columns.map((col, i) => <th key={i} scope="col">{col}</th>)}</tr>
          </thead>
          <tbody>
            {data.rows.map((row, i) => (
              <tr key={i}>
                {row.map((cell, col) => (
                  <td key={col}>
                    {cell === null ? <em className="hd-meta">NULL</em>
                      : redis && col === 1 ? (cell === '-1' ? 'No expiry' : cell + 's')
                      : cell === '' ? <em className="hd-meta">Empty</em> : cell}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
        {!data.rows.length && <div className="hd-empty">No rows yet.</div>}
      </div>
      {data.truncated && <p className="hd-meta mt-2">Some results were shortened.</p>}
    </>
  )
}

function Postgres({ id, tables, project }: { id: string; tables: DatabaseSample; project?: boolean }) {
  const [index, setIndex] = useState(0)
  const row = tables.rows[index]
  if (!row) return <div className="hd-box hd-empty min-h-60">No tables yet.</div>
  return (
    <>
      {project ? (
        <div className="service-tables scrollbar-hide" role="group" aria-label="Tables">
          {tables.rows.map(([schema, name], i) => (
            <button key={i} type="button" aria-pressed={i === index} onClick={() => setIndex(i)}>
              {schema !== 'public' && schema + '.'}{name}
            </button>
          ))}
        </div>
      ) : tables.rows.length > 1 && (
        <select aria-label="Table" value={index} onChange={(event) => setIndex(Number(event.target.value))} className="hosting-control mb-3">
          {tables.rows.map(([schema, name], i) => <option value={i} key={i}>{schema}.{name}</option>)}
        </select>
      )}
      <Sample key={index} id={id} request={{ action: 'rows', schema: row[0]!, table: row[1]! }}>
        {(result) => <Rows data={result} />}
      </Sample>
      <p className="hd-meta mt-2 pl-0.5">Up to 50 rows, read only.{tables.truncated && ' Some tables are omitted.'}</p>
    </>
  )
}

function Redis({ id, keys, onNext }: { id: string; keys: DatabaseSample; onNext: (cursor: string) => void }) {
  const [index, setIndex] = useState(0)
  const selected = keys.rows[index]
  return (
    <>
      {selected ? (
        <div className="hd-box hd-redis">
          <div className="hd-keys hd-scroll" role="group" aria-label="Keys">
            {keys.rows.map(([label], i) => (
              <button key={i} type="button" aria-pressed={i === index} onClick={() => setIndex(i)}>
                <span className="truncate">{label}</span>
              </button>
            ))}
          </div>
          <div className="min-w-0">
            <Sample key={index} id={id} request={{ action: 'value', key: selected[1]! }}>
              {(result) => <Rows data={result} redis />}
            </Sample>
          </div>
        </div>
      ) : <div className="hd-box hd-empty min-h-60">{keys.next_cursor ? 'No keys in this batch.' : 'No keys found.'}</div>}
      <p className="hd-meta mt-2 pl-0.5">One sample per key, read only.{keys.truncated && ' Some keys are omitted.'}</p>
      {keys.next_cursor && <button type="button" className="hosting-control mt-2" onClick={() => onNext(keys.next_cursor!)}>Next keys</button>}
    </>
  )
}

export function DatabaseInspector({ db, project }: { db: AppDatabase; project?: boolean }) {
  const [cursor, setCursor] = useState<string>()
  return (
    <div {...replayBlock}>
      {db.kind === 'postgres' ? (
        <Sample id={db.id} request={{ action: 'tables' }}>
          {(tables) => <Postgres id={db.id} tables={tables} project={project} />}
        </Sample>
      ) : (
        <>
          <Sample key={cursor ?? 'first'} id={db.id} request={{ action: 'keys', cursor }}>
            {(keys) => <Redis id={db.id} keys={keys} onNext={setCursor} />}
          </Sample>
          {cursor && <button type="button" className="hosting-control mt-2 ml-2" onClick={() => setCursor(undefined)}>First keys</button>}
        </>
      )}
    </div>
  )
}
