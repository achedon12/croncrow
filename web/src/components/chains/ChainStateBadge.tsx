import { useI18n } from '../../i18n/useI18n'
import type { ChainState } from '../../lib/types'
import { Badge } from '../ui/Badge'
import { CHAIN_STATE } from './chainState'

export function ChainStateBadge({ state }: { state: ChainState }) {
  const { t } = useI18n()
  const { tone, icon } = CHAIN_STATE[state]
  return (
    <Badge tone={tone} icon={icon}>
      {t(`chains.state.${state}`)}
    </Badge>
  )
}
