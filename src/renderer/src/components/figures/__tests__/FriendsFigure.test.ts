// The friends picture: each card says what its friend listens with and
// under which head the others' servers stand.
import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import FriendsFigure from '../FriendsFigure.vue'

const vuetify = createVuetify({ components, directives })

describe('FriendsFigure', () => {
  it("puts the others' servers under each friend's own head", () => {
    const wrapper = mount(FriendsFigure, {
      props: {
        friends: [
          {
            id: 'b',
            name: 'Friend B',
            sub: 'Beacon',
            shares: { icon: 'mdi-bookshelf', name: 'Own library' },
            listensWith: {
              icon: 'mdi-server',
              name: 'Their Beacon',
              sub: 'Signed in to its own library',
            },
            reachesHead: 'Added servers',
            reaches: [{ icon: 'logo:jellyfin', name: "C's Jellyfin" }],
          },
          {
            id: 'c',
            name: 'Friend C',
            sub: 'Jellyfin only',
            shares: { icon: 'logo:jellyfin', name: 'Jellyfin' },
            listensWith: { icon: 'mdi-apps', name: 'A separate app for each server', sub: '' },
            reachesHead: 'Signs in to each',
            reaches: [{ icon: 'logo:beacon', name: "B's own library" }],
          },
        ],
      },
      global: { plugins: [vuetify] },
    })
    const cards = wrapper.findAll('.friends-figure__card')
    expect(cards[0]!.text()).toContain('Added servers')
    expect(cards[0]!.text()).toContain("C's Jellyfin")
    expect(cards[1]!.text()).toContain('Signs in to each')
    expect(cards[1]!.text()).not.toContain('Added servers')
  })
})
