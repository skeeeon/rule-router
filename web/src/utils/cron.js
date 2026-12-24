// What a cron expression means, and when it runs next.

import { CronExpressionParser } from 'cron-parser'
import cronstrue from 'cronstrue'

export const PRESETS = [
  { label: 'Every minute',    cron: '* * * * *' },
  { label: 'Every 5 min',     cron: '*/5 * * * *' },
  { label: 'Hourly',          cron: '0 * * * *' },
  { label: 'Daily 9am',       cron: '0 9 * * *' },
  { label: 'Weekdays 9am',    cron: '0 9 * * 1-5' },
  { label: 'Weekly Mon 9am',  cron: '0 9 * * 1' },
  { label: 'Monthly 1st 9am', cron: '0 9 1 * *' },
]

// '' when the expression cannot be read.
export function describe(str) {
  if (!str || typeof str !== 'string') return ''
  const every = str.trim().match(/^@every\s+(\S+)$/)
  if (every) return `Every ${every[1]}, counted from when the scheduler starts`
  try {
    return cronstrue.toString(str.trim(), { throwExceptionOnParseError: true })
  } catch {
    return ''
  }
}

// The next n runs as Dates. Empty when the expression cannot be read.
export function nextRuns(str, n = 3, tz = '') {
  if (!str || typeof str !== 'string') return []
  try {
    const iter = CronExpressionParser.parse(str.trim(), tz ? { tz } : {})
    return Array.from({ length: n }, () => iter.next().toDate())
  } catch {
    return []
  }
}
