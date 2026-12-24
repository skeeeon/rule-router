// The open files, kept in this browser between visits.

const KEY = 'ruleBuilder.files'
const OLD_KEY = 'ruleBuilder.rules'

export async function loadFiles() {
  const saved = localStorage.getItem(KEY)
  if (saved) return JSON.parse(saved)
  const old = localStorage.getItem(OLD_KEY)
  if (!old) return []
  const { convertSavedRules } = await import('./migrate.js')
  // The old copy is left where it is, as a backup.
  return convertSavedRules(old)
}

export function saveFiles(files) {
  localStorage.setItem(KEY, JSON.stringify(files.map(({ name, text }) => ({ name, text }))))
}
