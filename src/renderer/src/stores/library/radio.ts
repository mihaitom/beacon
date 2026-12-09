/** The server's internet radio stations. */
import type { LibraryContext } from './context'

export interface RadioActions {
  fetchRadioStations(): Promise<void>
  saveRadioStation(name: string, streamUrl: string, homePageUrl?: string): Promise<void>
  updateRadioStation(
    id: string,
    name: string,
    streamUrl: string,
    homePageUrl?: string,
  ): Promise<void>
  deleteRadioStation(id: string): Promise<void>
}

export const radioActions: RadioActions & ThisType<LibraryContext> = {
  async fetchRadioStations(): Promise<void> {
    await this.withLoading(async () => {
      this.radioStations = await this.client().getInternetRadioStations()
    })
  },

  async saveRadioStation(name: string, streamUrl: string, homePageUrl = ''): Promise<void> {
    await this.withLoading(async () => {
      await this.client().createInternetRadioStation(name, streamUrl, homePageUrl)
      await this.fetchRadioStations()
    })
  },

  async updateRadioStation(
    id: string,
    name: string,
    streamUrl: string,
    homePageUrl = '',
  ): Promise<void> {
    await this.withLoading(async () => {
      await this.client().updateInternetRadioStation(id, name, streamUrl, homePageUrl)
      await this.fetchRadioStations()
    })
  },

  async deleteRadioStation(id: string): Promise<void> {
    await this.withLoading(async () => {
      await this.client().deleteInternetRadioStation(id)
      this.radioStations = this.radioStations.filter((r) => r.id !== id)
    })
  },
}
