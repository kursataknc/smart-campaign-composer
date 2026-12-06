import type { CampaignStatus } from '../api/types'

export const statusLabels: Record<CampaignStatus, string> = {
  draft: 'Draft',
  approved: 'Approved, waiting to start',
  sending: 'Sending',
  completed: 'Completed',
  cancelled: 'Cancelled',
}
