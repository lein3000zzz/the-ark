import { ExternalLink } from '~/components/external-link'
import { parseMarkdown, type Block, type Inline } from '~/lib/markdown'

/** Release notes and the like, as elements: no HTML in them is ever used as such. */
export function Markdown({ source }: { source: string }) {
  return (
    <div className="grid grid-cols-1 gap-3 text-sm wrap-anywhere">
      {/* The text never changes in part, so the place in it is as good as a name. */}
      {parseMarkdown(source).map((block, index) => (
        // oxlint-disable-next-line react/no-array-index-key
        <BlockView key={index} block={block} />
      ))}
    </div>
  )
}

function BlockView({ block }: { block: Block }) {
  switch (block.kind) {
    case 'heading':
      return (
        <h4 className="font-medium">
          <Line parts={block.content} />
        </h4>
      )
    case 'paragraph':
      return (
        <p>
          <Line parts={block.content} />
        </p>
      )
    case 'code':
      return <pre className="lein-code overflow-x-auto">{block.text}</pre>
    case 'list': {
      const items = block.items.map((item, index) => (
        // oxlint-disable-next-line react/no-array-index-key
        <li key={index}>
          <Line parts={item} />
        </li>
      ))

      return block.ordered ? (
        <ol className="grid list-decimal gap-1 ps-5" start={block.start}>
          {items}
        </ol>
      ) : (
        <ul className="grid list-disc gap-1 ps-5">{items}</ul>
      )
    }
  }
}

function Line({ parts }: { parts: Inline[] }) {
  return parts.map((part, index) => (
    // oxlint-disable-next-line react/no-array-index-key
    <Part key={index} part={part} />
  ))
}

function Part({ part }: { part: Inline }) {
  switch (part.kind) {
    case 'text':
      return part.text
    case 'code':
      return <code className="lein-code">{part.text}</code>
    case 'strong':
      return <strong className="font-medium">{part.text}</strong>
    case 'emphasis':
      return <em>{part.text}</em>
    case 'link':
      return <ExternalLink to={part.to}>{part.text}</ExternalLink>
  }
}
