/** The text file with the recovery codes. */
export function recoveryCodesFile(codes: string[]): string {
  return [
    'Recovery codes for The Ark',
    '',
    'Each code works once, in place of the code from the mail.',
    'Keep them where nobody else can read them.',
    '',
    ...codes,
    '',
  ].join('\n')
}
