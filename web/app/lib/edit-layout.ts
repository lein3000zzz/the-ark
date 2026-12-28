/** Set in the address of the overview while its layout is being edited. */
export const EDIT_PARAM = 'edit'

/** Where the overview's layout can be edited, or, if it is being edited, where it is not. */
export function toggledLayoutPath({ pathname, search }: { pathname: string; search: string }) {
  const editing = pathname === '/' && new URLSearchParams(search).has(EDIT_PARAM)

  return editing ? '/' : `/?${EDIT_PARAM}=1`
}
