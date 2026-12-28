import type { ReactNode } from 'react'

/** The one box of a page outside the dashboard. */
export function AuthCard({ title, children }: { title: string; children: ReactNode }) {
  return (
    <main className="grid min-h-dvh place-items-center p-4">
      <div className="lein-box w-full max-w-md p-6 sm:p-8">
        <header className="mb-6 grid justify-items-center gap-3 text-center">
          <img src="/icon.svg" width="44" height="44" alt="The Ark" />
          <h1 className="text-xl font-medium">{title}</h1>
        </header>
        {children}
      </div>
    </main>
  )
}
