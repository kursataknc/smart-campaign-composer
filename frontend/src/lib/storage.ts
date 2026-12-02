// The only thing kept in the browser: the id of the last campaign. Storage can
// be missing or throw (private mode, disabled cookies); that must never break
// the app, so every access is guarded.
const KEY = 'composer.lastCampaignId'

export function getLastCampaignId(): string | null {
  try {
    return localStorage.getItem(KEY)
  } catch {
    return null
  }
}

export function setLastCampaignId(id: string): void {
  try {
    localStorage.setItem(KEY, id)
  } catch {
    // ignore: the URL still carries the id
  }
}

export function clearLastCampaignId(): void {
  try {
    localStorage.removeItem(KEY)
  } catch {
    // ignore
  }
}
