import { BellRing, Hash, Mail, MessageSquare, Webhook, type LucideIcon } from 'lucide-react'
import type { MessageKey } from '../i18n/en'
import type { AlertEvent, Channel, ChannelType } from './types'

export const CHANNEL_TYPES: ChannelType[] = ['email', 'webhook', 'discord', 'slack', 'ntfy']
export const ALERT_EVENTS: AlertEvent[] = ['failure', 'missed', 'host_offline', 'recovered']
export const SECRET_MASK = '••••'

interface ConfigField {
  key: string
  label: MessageKey
  help?: MessageKey
  type: 'url' | 'text' | 'password'
  required: boolean
  placeholder?: string
  secret?: boolean
}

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
  ntfy: [
    { key: 'url', label: 'channels.ntfyServer', type: 'url', required: true, placeholder: 'https://ntfy.sh' },
    { key: 'topic', label: 'channels.topic', type: 'text', required: true, placeholder: 'croncrow-alerts' },
    { key: 'token', label: 'channels.token', type: 'password', required: false, secret: true },
  ],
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
  ntfy: BellRing,
}

/** What the channel points at, without secrets. */
export function channelTarget(channel: Channel): string {
  const { config } = channel
  if (channel.type === 'email') return config.to ?? ''
  try {
    const url = new URL(config.url ?? '')
    if (channel.type === 'ntfy') return `${url.host}/${config.topic ?? ''}`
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
