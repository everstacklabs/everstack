import { inputParts } from './results'

export function InputDetails({
  value,
  expanded = false,
}: {
  value: unknown
  expanded?: boolean
}) {
  const { fields } = inputParts(value)
  if (!fields.length) return null
  const details = (
    <dl className="my-1 space-y-1.5 whitespace-pre-wrap [overflow-wrap:anywhere]">
      {fields.map(([name, content]) => (
        <div key={name}>
          <dt className="text-xs font-medium text-brand-main-300">
            {name === 'context' ? 'Context' : name}
          </dt>
          <dd>
            {typeof content === 'string'
              ? content || '""'
              : JSON.stringify(content, null, 2)}
          </dd>
        </div>
      ))}
    </dl>
  )
  if (expanded) return details
  return (
    <details className="py-0.5 text-xs">
      <summary className="w-fit cursor-pointer text-brand-main-200 hover:text-brand-main-50">
        {fields.length === 1 && fields[0][0] === 'context'
          ? 'View context'
          : 'View input fields'}
      </summary>
      {details}
    </details>
  )
}
