import { Star } from 'lucide-react'
import { useState } from 'react'

import { ExternalLink } from '~/components/external-link'
import { filterDashboards, tagsOf, type GrafanaDashboard } from '~/lib/grafana'

interface DashboardsProps {
  dashboards: GrafanaDashboard[]
  /** How many there are, of which some may have been left out. */
  total: number | null
}

/** The dashboards of Grafana, which open there. */
export function Dashboards({ dashboards, total }: DashboardsProps) {
  const [query, setQuery] = useState('')
  const [chosen, setChosen] = useState('')
  const tags = tagsOf(dashboards)
  // The last dashboard with it may be gone.
  const tag = tags.includes(chosen) ? chosen : ''
  const shown = filterDashboards(dashboards, tag, query)

  return (
    <section
      className="lein-box grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4 p-5"
      aria-labelledby="dashboards-title"
    >
      <h2 id="dashboards-title" className="font-medium">
        Dashboards
      </h2>
      <div className="flex flex-wrap items-center gap-3">
        <input
          type="search"
          className="lein-field w-full sm:w-56"
          aria-label="Search dashboards"
          placeholder="Title, folder or tag"
          value={query}
          onChange={({ target }) => setQuery(target.value)}
        />
        {tags.length > 0 && (
          <select
            className="lein-field w-auto!"
            aria-label="Tag"
            value={tag}
            onChange={({ target }) => setChosen(target.value)}
          >
            <option value="">All tags</option>
            {tags.map((name) => (
              <option key={name} value={name}>
                {name}
              </option>
            ))}
          </select>
        )}
        <output className="ml-auto text-xs text-muted-foreground">
          {shown.length} of {dashboards.length}
        </output>
      </div>
      {total !== null && total > dashboards.length && (
        <p className="text-xs text-muted-foreground">
          Grafana has {total >= 1000 ? '1000 or more' : total}. A tag in the settings of this
          connector chooses which are listed here.
        </p>
      )}
      {shown.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          {total === null
            ? 'The dashboards could not be read.'
            : dashboards.length === 0
              ? 'There are no dashboards that the service account may see and the settings let through.'
              : 'No dashboard fits.'}
        </p>
      ) : (
        <div className="overflow-x-auto">
          <table className="lein-table">
            <thead>
              <tr>
                <th scope="col">Title</th>
                <th scope="col">Folder</th>
                <th scope="col">Tags</th>
              </tr>
            </thead>
            <tbody>
              {shown.map(({ uid, title, folder, tags: own, starred, url }, index) => (
                <tr key={uid || `${title} ${index}`}>
                  <th scope="row" className="min-w-48">
                    <span className="inline-flex items-center gap-2">
                      <ExternalLink to={url}>{title}</ExternalLink>
                      {starred && <Star size={12} aria-label="Starred" />}
                    </span>
                  </th>
                  <td className="text-muted-foreground">{folder || '–'}</td>
                  <td>
                    <span className="flex flex-wrap gap-1">
                      {own.length === 0 && '–'}
                      {own.map((name) => (
                        <button
                          key={name}
                          type="button"
                          className="lein-chip cursor-pointer hover:text-foreground focus-visible:outline-2 focus-visible:outline-neon"
                          aria-label={`Only dashboards with the tag ${name}`}
                          onClick={() => setChosen(name)}
                        >
                          {name}
                        </button>
                      ))}
                    </span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  )
}
