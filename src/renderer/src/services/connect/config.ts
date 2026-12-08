import { fetchConnect } from './http'
import type { ConfigRequest, ConfigResponse, HealthResponse } from './types'

export async function postConfig(req: ConfigRequest): Promise<ConfigResponse> {
  return fetchConnect<ConfigResponse>('/config', { method: 'POST', body: req })
}

export async function getHealth(): Promise<HealthResponse> {
  return fetchConnect<HealthResponse>('/health')
}
