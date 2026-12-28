import { useEffect, useRef, useState } from 'react'

import { Field } from '~/components/form'
import { SelectField } from '~/components/form-select'
import {
  expectsAnything,
  isJSONOp,
  JSON_OPS,
  type Assertions,
  type JSONOp,
  type Problem,
} from '~/lib/assertions'

const MAX_TEXT = 500

interface AssertionFieldsProps {
  saved: Assertions | undefined
  /** What is wrong with what was entered, a new one for each try. */
  problem: Problem | null
}

/** What is expected of an answer besides that there is one. readAssertions reads it. */
export function AssertionFields({ saved, problem }: AssertionFieldsProps) {
  const fold = useRef<HTMLDetailsElement>(null)
  const [op, setOp] = useState<JSONOp>(saved?.json_op ?? 'exists')

  // It may have been closed over the field that is wrong.
  useEffect(() => {
    if (problem && fold.current) {
      fold.current.open = true
      fold.current.querySelector<HTMLElement>(`[name="${problem.field}"]`)?.focus()
    }
  }, [problem])

  /** What a field has instead of its hint while it is wrong. */
  const checked = (name: string, hint: string) =>
    problem?.field === name
      ? {
          name,
          'aria-invalid': true,
          hint: <span className="text-destructive">{problem.text}</span>,
        }
      : { name, hint }

  return (
    <details ref={fold} className="lein-fold text-sm" open={expectsAnything(saved)}>
      <summary>Assertions</summary>
      <div className="grid gap-4 pt-4">
        <p className="text-xs text-muted-foreground">
          An answer that is not like this counts as degraded. What is empty is not looked at.
        </p>
        <div className="grid items-start gap-4 sm:grid-cols-2">
          <Field
            {...checked('expected_statuses', 'Empty is all below 400.')}
            label="Expected statuses"
            defaultValue={saved?.expected_statuses?.join(', ')}
            placeholder="200, 401, 403"
            autoComplete="off"
          />
          <Field
            {...checked('max_latency_ms', 'Until the answer begins.')}
            label="Longest latency (ms)"
            inputMode="numeric"
            defaultValue={saved?.max_latency_ms}
            placeholder="500"
            autoComplete="off"
          />
          <Field
            label="Body contains"
            name="body_contains"
            defaultValue={saved?.body_contains}
            maxLength={MAX_TEXT}
            autoComplete="off"
          />
          <Field
            label="Body does not contain"
            name="body_not_contains"
            defaultValue={saved?.body_not_contains}
            maxLength={MAX_TEXT}
            autoComplete="off"
          />
        </div>
        <div
          className={`grid items-start gap-4 ${
            op === 'exists' ? 'sm:grid-cols-[1fr_7rem]' : 'sm:grid-cols-[1fr_7rem_1fr]'
          }`}
        >
          <Field
            label="JSON path"
            name="json_path"
            hint="Names and positions, with dots."
            defaultValue={saved?.json_path}
            placeholder="checks.0.status"
            maxLength={MAX_TEXT}
            autoComplete="off"
          />
          <SelectField
            label="Comparison"
            name="json_op"
            options={JSON_OPS}
            value={op}
            onChange={({ target }) => {
              if (isJSONOp(target.value)) {
                setOp(target.value)
              }
            }}
          />
          {op !== 'exists' && (
            <Field
              label="JSON value"
              name="json_value"
              defaultValue={saved?.json_value}
              maxLength={MAX_TEXT}
              autoComplete="off"
            />
          )}
        </div>
        <div className="grid items-start gap-4 sm:grid-cols-2">
          <Field
            label="Header"
            name="header_name"
            defaultValue={saved?.header_name}
            placeholder="Content-Type"
            maxLength={MAX_TEXT}
            autoComplete="off"
          />
          <Field
            label="Header contains"
            name="header_contains"
            hint="Empty is anything."
            defaultValue={saved?.header_contains}
            placeholder="application/json"
            maxLength={MAX_TEXT}
            autoComplete="off"
          />
        </div>
      </div>
    </details>
  )
}
