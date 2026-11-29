import { apiClient } from './client'

export interface MonitorSubscriptionOptions {
  warning: boolean
  critical: boolean
  price: boolean
  locale: 'zh' | 'en'
}
export interface MonitorSubscription extends MonitorSubscriptionOptions {
  group_id: number
  subscribed_at: string
}

export const monitorSubscriptionsApi = {
  async list(): Promise<MonitorSubscription[]> {
    return (await apiClient.get<MonitorSubscription[]>('/monitor-subscriptions')).data
  },
  async save(groupId: number, options: MonitorSubscriptionOptions): Promise<MonitorSubscription> {
    return (await apiClient.put<MonitorSubscription>(`/monitor-subscriptions/${groupId}`, options)).data
  },
  async remove(groupId: number): Promise<void> {
    await apiClient.delete(`/monitor-subscriptions/${groupId}`)
  },
}
