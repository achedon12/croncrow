import {
  BellRing,
  Hash,
  LifeBuoy,
  Mail,
  Megaphone,
  MessageCircle,
  MessageSquare,
  MessagesSquare,
  MonitorSmartphone,
  Send,
  Siren,
  Waypoints,
  Smartphone,
  UsersRound,
  Webhook,
  type LucideIcon,
} from 'lucide-react'
import type { MessageKey } from '../i18n/en'
import type { AlertEvent, Channel, ChannelEvent, ChannelType } from './types'

export const CHANNEL_TYPES: ChannelType[] = [
  'email',
  'webhook',
  'discord',
  'slack',
  'teams',
  'mattermost',
  'ntfy',
  'telegram',
  'gotify',
  'matrix',
  'pushover',
  'pagerduty',
  'opsgenie',
  'apprise',
  'webpush',
]
/** Incident management services: they follow incidents, opening an alert and resolving it. */
export const INCIDENT_SERVICE_TYPES: ChannelType[] = ['pagerduty', 'opsgenie']
/** Chat channels whose message text can be a template (config key "template"). */
export const CHAT_TEMPLATE_TYPES: ChannelType[] = ['teams', 'mattermost']
export const ALERT_EVENTS: AlertEvent[] = ['failure', 'missed', 'duration', 'host_offline', 'recovered']
/**
 * Every event a channel can receive; disk space, duration anomalies (also sent with the duration
 * alerts), reliability objectives, runs during a freeze period, the weekly digest and schedule changes are opt-in.
 */
export const CHANNEL_EVENTS: ChannelEvent[] = [...ALERT_EVENTS, 'duration_anomaly', 'disk_space', 'slo', 'freeze', 'schedule_changed', 'digest']
export const SECRET_MASK = '••••'

/** Optional custom body of the generic webhook (config keys), and their limits (docs/api.md). */
export const WEBHOOK_BODY_KEYS = ['template', 'content_type', 'headers'] as const
export const TEMPLATE_MAX = 16 * 1024
export const HEADERS_MAX = 20

/** An Apprise channel's two modes: a configuration key saved on the Apprise server, or the services' URLs. */
export type AppriseMode = 'key' | 'urls'
/** The config keys of each mode (docs/alerts.md#apprise); only the chosen mode's are sent. */
export const APPRISE_MODE_KEYS: Record<AppriseMode, string[]> = { key: ['config_key', 'tag'], urls: ['urls'] }
export const APPRISE_URLS_MAX = 20
export const APPRISE_URL_LENGTH = 1024
export const APPRISE_URLS_SIZE = 8 * 1024
/** Apprise's own rule for configuration keys. */
export const APPRISE_KEY = /^[A-Za-z0-9_-]{1,64}$/
const APPRISE_SERVICE_URL = /^[A-Za-z][A-Za-z0-9+.-]{1,31}:\/\/\S+$/

/** The services' URLs of an Apprise channel: one per line, or separated by commas or spaces. */
export function appriseUrls(value: string): string[] {
  return value.split(/[\s,]+/).filter(Boolean)
}

/** What is wrong with an Apprise channel's URLs: too many, or the 1-based position of one that is not an Apprise URL. */
export function appriseUrlsProblem(value: string): { tooMany: true } | { invalid: number } | null {
  const urls = appriseUrls(value)
  if (urls.length > APPRISE_URLS_MAX) return { tooMany: true }
  const index = urls.findIndex((url) => url.length > APPRISE_URL_LENGTH || !APPRISE_SERVICE_URL.test(url))
  return index === -1 ? null : { invalid: index + 1 }
}

interface ConfigField {
  key: string
  label: MessageKey
  help?: MessageKey
  type: 'url' | 'text' | 'password' | 'select'
  required: boolean
  placeholder?: string
  secret?: boolean
  /** The choices of a select; the empty value is the default, labelled by its own key. */
  options?: { value: string; label: MessageKey }[]
}

const REGION_OPTIONS: ConfigField['options'] = [
  { value: '', label: 'channels.regionUS' },
  { value: 'eu', label: 'channels.regionEU' },
]

export const CONFIG_FIELDS: Record<ChannelType, ConfigField[]> = {
  email: [
    { key: 'to', label: 'channels.to', help: 'channels.toHelp', type: 'text', required: true, placeholder: 'ops@example.com' },
  ],
  webhook: [
    {
      key: 'url',
      label: 'channels.url',
      help: 'channels.webhookHelp',
      type: 'url',
      required: true,
      placeholder: 'https://example.com/hooks/croncrow',
    },
    { key: 'secret', label: 'channels.secret', help: 'channels.secretHelp', type: 'password', required: false, secret: true },
  ],
  discord: [
    {
      key: 'url',
      label: 'channels.url',
      help: 'channels.discordHelp',
      type: 'url',
      required: true,
      placeholder: 'https://discord.com/api/webhooks/…',
    },
  ],
  slack: [
    {
      key: 'url',
      label: 'channels.url',
      help: 'channels.slackHelp',
      type: 'url',
      required: true,
      placeholder: 'https://hooks.slack.com/services/…',
    },
  ],
  teams: [
    {
      key: 'url',
      label: 'channels.url',
      help: 'channels.teamsHelp',
      type: 'url',
      required: true,
      placeholder: 'https://….logic.azure.com/workflows/…',
    },
  ],
  mattermost: [
    {
      key: 'url',
      label: 'channels.url',
      help: 'channels.mattermostHelp',
      type: 'url',
      required: true,
      placeholder: 'https://mattermost.example.com/hooks/…',
    },
    { key: 'channel', label: 'channels.mattermostChannel', help: 'channels.mattermostChannelHelp', type: 'text', required: false, placeholder: 'ops-alerts' },
    { key: 'username', label: 'channels.mattermostUsername', type: 'text', required: false, placeholder: 'Croncrow' },
  ],
  ntfy: [
    { key: 'url', label: 'channels.ntfyServer', type: 'url', required: true, placeholder: 'https://ntfy.sh' },
    { key: 'topic', label: 'channels.topic', type: 'text', required: true, placeholder: 'croncrow-alerts' },
    { key: 'token', label: 'channels.token', type: 'password', required: false, secret: true },
  ],
  telegram: [
    { key: 'token', label: 'channels.botToken', help: 'channels.telegramTokenHelp', type: 'password', required: true, secret: true, placeholder: '123456:ABC-DEF…' },
    { key: 'chat_id', label: 'channels.chatId', help: 'channels.chatIdHelp', type: 'text', required: true, placeholder: '-1001234567890' },
  ],
  gotify: [
    { key: 'url', label: 'channels.gotifyServer', type: 'url', required: true, placeholder: 'https://gotify.example.com' },
    { key: 'token', label: 'channels.appToken', help: 'channels.gotifyTokenHelp', type: 'password', required: true, secret: true },
  ],
  matrix: [
    { key: 'url', label: 'channels.homeserver', type: 'url', required: true, placeholder: 'https://matrix.example.org' },
    { key: 'room_id', label: 'channels.roomId', help: 'channels.roomIdHelp', type: 'text', required: true, placeholder: '!abcdef:example.org' },
    { key: 'token', label: 'channels.accessToken', help: 'channels.matrixTokenHelp', type: 'password', required: true, secret: true },
  ],
  pushover: [
    { key: 'token', label: 'channels.appToken', help: 'channels.pushoverTokenHelp', type: 'password', required: true, secret: true },
    { key: 'user_key', label: 'channels.userKey', help: 'channels.userKeyHelp', type: 'password', required: true, secret: true },
  ],
  pagerduty: [
    { key: 'routing_key', label: 'channels.routingKey', help: 'channels.routingKeyHelp', type: 'password', required: true, secret: true },
    { key: 'region', label: 'channels.region', help: 'channels.pagerdutyRegionHelp', type: 'select', required: false, options: REGION_OPTIONS },
    {
      key: 'severity',
      label: 'channels.severity',
      help: 'channels.severityHelp',
      type: 'select',
      required: false,
      options: [
        { value: '', label: 'channels.byEvent' },
        { value: 'critical', label: 'channels.severity.critical' },
        { value: 'error', label: 'channels.severity.error' },
        { value: 'warning', label: 'channels.severity.warning' },
        { value: 'info', label: 'channels.severity.info' },
      ],
    },
  ],
  opsgenie: [
    { key: 'api_key', label: 'channels.apiKey', help: 'channels.opsgenieKeyHelp', type: 'password', required: true, secret: true },
    { key: 'region', label: 'channels.region', help: 'channels.opsgenieRegionHelp', type: 'select', required: false, options: REGION_OPTIONS },
    {
      key: 'priority',
      label: 'channels.priority',
      help: 'channels.priorityHelp',
      type: 'select',
      required: false,
      options: [
        { value: '', label: 'channels.byEvent' },
        { value: 'P1', label: 'channels.priority.P1' },
        { value: 'P2', label: 'channels.priority.P2' },
        { value: 'P3', label: 'channels.priority.P3' },
        { value: 'P4', label: 'channels.priority.P4' },
        { value: 'P5', label: 'channels.priority.P5' },
      ],
    },
  ],
  // The mode and its keys (config_key and tag, or urls) are in AppriseFields.
  apprise: [
    {
      key: 'url',
      label: 'apprise.server',
      help: 'apprise.serverHelp',
      type: 'url',
      required: true,
      placeholder: 'https://apprise.example.com',
    },
    {
      key: 'format',
      label: 'apprise.format',
      type: 'select',
      required: false,
      options: [
        { value: '', label: 'apprise.format.text' },
        { value: 'markdown', label: 'apprise.format.markdown' },
      ],
    },
    { key: 'token', label: 'channels.token', help: 'apprise.tokenHelp', type: 'password', required: false, secret: true },
    { key: 'username', label: 'apprise.username', help: 'apprise.basicHelp', type: 'text', required: false },
    { key: 'password', label: 'apprise.password', type: 'password', required: false, secret: true },
  ],
  // Recipients are chosen with WebPushRecipients (the "users" setting).
  webpush: [],
}

/** Ids from a web push channel's "users" setting: account ids separated by commas; none means everyone. */
export function parseUserIds(value: string | undefined): number[] {
  return (value ?? '')
    .split(',')
    .map((part) => Number(part.trim()))
    .filter((id) => Number.isInteger(id) && id > 0)
}

export function isHttpUrl(value: string) {
  try {
    const url = new URL(value)
    return url.protocol === 'https:' || url.protocol === 'http:'
  } catch {
    return false
  }
}

export const CHANNEL_ICON: Record<ChannelType, LucideIcon> = {
  email: Mail,
  webhook: Webhook,
  discord: MessageSquare,
  slack: Hash,
  teams: UsersRound,
  mattermost: MessageCircle,
  ntfy: BellRing,
  telegram: Send,
  gotify: Megaphone,
  matrix: MessagesSquare,
  pushover: Smartphone,
  pagerduty: Siren,
  opsgenie: LifeBuoy,
  apprise: Waypoints,
  webpush: MonitorSmartphone,
}

/** What the channel points at, without secrets. */
export function channelTarget(channel: Channel): string {
  const { config } = channel
  if (channel.type === 'email') return config.to ?? ''
  if (channel.type === 'telegram') return config.chat_id ?? ''
  if (channel.type === 'pushover') return 'api.pushover.net'
  if (channel.type === 'pagerduty') return config.region === 'eu' ? 'events.eu.pagerduty.com' : 'events.pagerduty.com'
  if (channel.type === 'opsgenie') return config.region === 'eu' ? 'api.eu.opsgenie.com' : 'api.opsgenie.com'
  try {
    const url = new URL(config.url ?? '')
    if (channel.type === 'ntfy') return `${url.host}/${config.topic ?? ''}`
    if (channel.type === 'matrix') return `${config.room_id ?? ''} · ${url.host}`
    // The server masks the secret part of webhook URLs; the query string is left out.
    let path = url.pathname
    try {
      path = decodeURIComponent(path)
    } catch {
      // Keep it encoded.
    }
    return url.host + (path.length > 1 ? path : '')
  } catch {
    return config.url ?? ''
  }
}
