// The rules rule-cli ships as templates, for the "Add rule" menu. They are read
// from the CLI's own folder, so there is one copy.

import { readRules } from './document.js'

const FILES = import.meta.glob('../../../cmd/rule-cli/templates/*.yaml', { query: '?raw', import: 'default', eager: true })

const BLANK = {
  label: 'Blank rule',
  info: 'A NATS message in, a NATS message out',
  text: `- name: «My rule»
  trigger:
    nats:
      subject: "sensors.>"
  action:
    nats:
      subject: "alerts"
      payload: |
        {"message": "text", "at": "{@timestamp()}"}`,
}

const GROUPS = { nats: 'Started by NATS', http: 'Started by HTTP', schedule: 'Started by a schedule' }

export const TEMPLATES = [
  BLANK,
  ...Object.values(FILES).map((file) => {
    const source = file.replace(/\r\n/g, '\n')
    const { rules } = readRules(source)
    const { name, trigger } = rules[0].value
    // Without the header about the template file itself.
    return { label: name, group: GROUPS[Object.keys(trigger)[0]], text: source.slice(rules[0].from) }
  }).sort((a, b) => Object.values(GROUPS).indexOf(a.group) - Object.values(GROUPS).indexOf(b.group)),
]
