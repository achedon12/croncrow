// Limits shared by forms; the server checks the same ones (docs/api.md).
export const MIN_PASSWORD = 10
export const RETENTION = { min: 1, max: 3650 }
/** Output kept per run by a retention rule (1.0): the choices offered, 1 KiB to 10 MiB on the server. */
export const RETENTION_OUTPUT_CHOICES = [4096, 16_384, 65_536, 262_144, 1_048_576, 4_194_304, 10_485_760]
export const RETENTION_OUTPUT = { min: 1024, max: 10_485_760 }
export const GRACE = { min: 1, max: 1440 }
export const AUDIT_RETENTION = { min: 1, max: 3650 }
/** The longest note on a run or an incident, in characters. */
export const NOTE_MAX = 10000
/** The longest post-mortem, in bytes of UTF-8 (100 KB). */
export const POSTMORTEM_MAX_BYTES = 100 * 1024
/** The longest follow-up action of a post-mortem, in characters, and the most actions. */
export const POSTMORTEM_ACTION_MAX = 500
export const POSTMORTEM_ACTIONS_MAX = 50
/** Status page announcements: the longest title and text, in characters, and the longest maintenance, in days. */
export const ANNOUNCEMENT_TITLE_MAX = 150
export const ANNOUNCEMENT_TEXT_MAX = 5000
export const MAINTENANCE_MAX_DAYS = 31
/** Deployment markers: the longest title, description and link, in characters. */
export const DEPLOY_TITLE_MAX = 200
export const DEPLOY_DESCRIPTION_MAX = 1000
export const DEPLOY_URL_MAX = 2048
