import { createContext, useContext } from 'react'

import { DEFAULT_APPEARANCE, type Appearance } from './appearance'

interface AppearanceContextValue {
  appearance: Appearance
  choose: (appearance: Appearance) => void
}

export const AppearanceContext = createContext<AppearanceContextValue>({
  appearance: DEFAULT_APPEARANCE,
  choose: () => {},
})

export const useAppearance = () => useContext(AppearanceContext)
