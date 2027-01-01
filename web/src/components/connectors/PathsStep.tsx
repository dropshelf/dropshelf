import { Plus } from 'lucide-react'
import { useEffect, useRef } from 'react'
import type { ScopeEntry } from '../../api/types'
import { pathRowError } from '../../lib/httpForm'
import Button from '../ui/Button'
import { FieldRow, FieldRows } from '../ui/FieldRows'
import { Input, Select } from '../ui/Input'
import Radios from './Radios'

type Value = { all: boolean; scope: ScopeEntry[] }

/**
 * PathsStep is what a grant on an API admits: every path with GET, or the methods and paths listed.
 * A path is a pattern: * stands for one part of it, and ** at the end for everything below. A row
 * that is wrong says so under it. The step holds what was typed as it was typed, also while every
 * GET path is chosen, so a change of mind finds the rows again; pathsComplete says whether it can be
 * saved, and pathsOf which rows are sent.
 */
export default function PathsStep({ name, value, onChange }: { name: string; value: Value; onChange: (v: Value) => void }) {
  const rows = value.scope
  const setRow = (i: number, patch: ScopeEntry) => onChange({ all: false, scope: rows.map((r, j) => (j === i ? { ...r, ...patch } : r)) })
  // Where the focus goes once the rows have changed: a new row's path, or after a removal the path
  // that took the row's place, never the next Remove, where a second Enter would take another row.
  const next = useRef<number | 'add' | null>(null)
  const addRef = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    const to = next.current
    if (to === null) return
    next.current = null
    if (to === 'add') addRef.current?.focus()
    else document.getElementById(`${name}-path-${to}`)?.focus()
  }, [rows.length, name])

  return (
    <div className="space-y-3">
      <Radios
        legend="What they may call"
        name={name}
        hideLegend
        value={value.all ? 'all' : 'chosen'}
        // Choosing paths with none listed opens the first row to type in.
        onChange={(v) => onChange(v === 'all' ? { all: true, scope: rows } : { all: false, scope: rows.length ? rows : [{ method: 'GET', path: '' }] })}
        options={[
          { value: 'all', title: 'Every GET path', help: 'Any path with GET, and whatever the API adds later. A POST needs its own path under These paths.' },
          { value: 'chosen', title: 'These paths', help: 'Only the methods and paths listed below.' },
        ]}
      />
      {!value.all && (
        <>
          <FieldRows
            label="Paths"
            lead
            columns={['Method', 'Path']}
            add={
              <Button
                ref={addRef}
                variant="secondary"
                size="sm"
                onClick={() => {
                  next.current = rows.length
                  onChange({ all: false, scope: [...rows, { method: 'GET', path: '' }] })
                }}
              >
                <Plus aria-hidden="true" />
                Add path
              </Button>
            }
          >
            {rows.map((r, i) => {
              const error = pathRowError(rows, i)
              return (
                <FieldRow
                  key={i}
                  lead
                  error={error}
                  errorId={`${name}-path-${i}-error`}
                  removeLabel={`Remove path ${i + 1}`}
                  onRemove={() => {
                    next.current = rows.length === 1 ? 'add' : Math.min(i, rows.length - 2)
                    onChange({ all: false, scope: rows.filter((_, j) => j !== i) })
                  }}
                >
                  <Select aria-label={`Path ${i + 1} method`} className="w-full min-w-0" value={r.method ?? 'GET'} onChange={(e) => setRow(i, { method: e.target.value as ScopeEntry['method'] })}>
                    <option>GET</option>
                    <option>POST</option>
                  </Select>
                  <Input id={`${name}-path-${i}`} aria-label={`Path ${i + 1}`} aria-describedby={error ? `${name}-path-${i}-error` : undefined} invalid={!!error} className="w-full min-w-0 font-mono" value={r.path ?? ''} onChange={(e) => setRow(i, { path: e.target.value })} placeholder="/repos/*/issues" autoComplete="off" spellCheck={false} />
                </FieldRow>
              )
            })}
          </FieldRows>
          <p className="text-xs text-text-muted">* stands for one part of a path, and ** at the end for everything below. GET /** is every GET path.</p>
          {rows.some((r) => r.method === 'POST') && <p className="text-xs text-text-muted">POST is for reads an API takes as a POST, such as a search. Nothing checks what a call puts in its body.</p>}
        </>
      )}
    </div>
  )
}
