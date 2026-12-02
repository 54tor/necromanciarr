import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ConfigSetting, ConfigSnapshot } from '@/api/types'
import { failure, installFakeApi, resetAppState, type FakeCall } from '@/test/fakeApi'
import { stubViewport } from '@/test/viewport'
import ConfigView from './ConfigView.vue'

const toastError = vi.fn()
vi.mock('vue-sonner', () => ({
  toast: {
    error: (message: string, options?: unknown) => toastError(message, options),
    success: vi.fn(),
  },
}))

const CLIENT_ID = 'http://qbittorrent.example.com:8080'
const ENCODED_CLIENT_ID = 'http%3A%2F%2Fqbittorrent.example.com%3A8080'
const ORPHAN_ID = 'http://gone.example.com:8080'

function configSnapshot(overrides: Partial<ConfigSnapshot> = {}): ConfigSnapshot {
  return {
    settings: {
      listen: {
        value: '127.0.0.1:8080',
        origin: 'default',
        locked: false,
        secret: false,
        set: false,
      },
      linkType: { value: 'symlink', origin: 'crossseed', locked: false, secret: false, set: true },
      language: { value: 'fr', origin: 'override', locked: false, secret: false, set: true },
      prowlarr: { value: null, origin: 'default', locked: false, secret: true, set: false },
    },
    lists: {
      torrentClients: [
        {
          itemId: CLIENT_ID,
          element: { user: 'films', url: CLIENT_ID, password: null, proxyKey: null },
          origin: 'override',
          drift: true,
        },
      ],
      linkDirs: [
        { itemId: '/data/a', element: { path: '/data/a' }, origin: 'cross-seed', drift: false },
        { itemId: '/data/b', element: { path: '/data/b' }, origin: 'added', drift: false },
      ],
    },
    orphans: [],
    restartRequired: false,
    reloadPending: false,
    ...overrides,
  }
}

const mounted: VueWrapper[] = []
async function mountView(routes: Parameters<typeof installFakeApi>[0]): Promise<{
  wrapper: VueWrapper
  calls: FakeCall[]
}> {
  const calls = installFakeApi(routes)
  const wrapper = mount(ConfigView, { attachTo: document.body })
  mounted.push(wrapper)
  await flushPromises()
  return { wrapper, calls }
}

const bodyElement = <Element extends HTMLElement>(testId: string) =>
  document.body.querySelector<Element>(`[data-testid="${testId}"]`)

const writeCalls = (calls: FakeCall[]) => calls.filter((call) => call.method !== 'GET')

async function clickInBody(testId: string): Promise<void> {
  bodyElement<HTMLButtonElement>(testId)?.click()
  await flushPromises()
}

describe('ConfigView', () => {
  beforeEach(() => {
    resetAppState()
    stubViewport(1280)
    toastError.mockClear()
  })
  afterEach(() => {
    mounted.splice(0).forEach((wrapper) => wrapper.unmount())
    vi.unstubAllGlobals()
    document.body.innerHTML = ''
  })

  it("ConfigView affiche l'origine de chaque valeur", async () => {
    const { wrapper } = await mountView({ 'GET /api/config': configSnapshot() })

    const originOf = (rowKey: string) =>
      wrapper.get(`tr[data-row-key="${rowKey}"] [data-testid="config-origin"]`).text()

    expect(originOf('listen')).toBe('Valeur par défaut')
    expect(originOf('linkType')).toBe('cross-seed')
    expect(originOf('language')).toBe('Surcharge')
    expect(originOf(`torrentClients:${CLIENT_ID}`)).toBe('Surcharge')
    expect(originOf('linkDirs:/data/a')).toBe('cross-seed')
    expect(originOf('linkDirs:/data/b')).toBe('Ajout')
  })

  it("ConfigView verrouille un réglage imposé par l'environnement", async () => {
    const settings = configSnapshot().settings!
    const locked = { ...settings.listen!, origin: 'env' as const, locked: true, set: true }
    const { wrapper } = await mountView({
      'GET /api/config': configSnapshot({ settings: { ...settings, listen: locked } }),
    })

    const lockedRow = wrapper.get('tr[data-row-key="listen"]')
    expect(lockedRow.get('[data-testid="config-origin"]').text()).toBe('Environnement')
    expect(lockedRow.get('[data-testid="config-locked"]').text()).toBe('Verrouillé')

    await wrapper.get('[data-testid="edit-setting-listen"]').trigger('click')
    await flushPromises()

    expect(bodyElement('config-locked-warning')?.textContent).toContain(
      'L’environnement impose cette valeur',
    )
  })

  it("ConfigView n'envoie pas un champ secret laissé vide", async () => {
    const { wrapper, calls } = await mountView({
      'GET /api/config': configSnapshot(),
      'PUT /api/config/lists/{list}/{itemId}': configSnapshot(),
    })

    await wrapper.get(`[data-testid="edit-item-torrentClients-${CLIENT_ID}"]`).trigger('click')
    await flushPromises()
    const secretInput = bodyElement<HTMLInputElement>('config-field-password')
    expect(secretInput?.dataset.masked).toBe('true')
    expect(secretInput?.value).toBe('')
    expect(bodyElement('config-field-password-state')?.textContent).toContain('Défini')
    const urlInput = bodyElement<HTMLInputElement>('config-field-url')
    expect(urlInput?.type).toBe('text')
    expect(urlInput?.value).toBe(CLIENT_ID)
    expect(bodyElement<HTMLInputElement>('config-field-proxyKey')?.dataset.masked).toBe('true')
    const nameInput = bodyElement<HTMLInputElement>('config-field-user')!
    expect(nameInput.value).toBe('films')
    nameInput.value = 'films-4k'
    nameInput.dispatchEvent(new Event('input'))
    await clickInBody('config-form-submit')

    const [written] = writeCalls(calls)
    expect(written?.method).toBe('PUT')
    expect(written?.path).toBe(`/api/config/lists/torrentClients/${ENCODED_CLIENT_ID}`)
    expect(written?.body).toEqual({
      element: { readOnly: false, url: CLIENT_ID, user: 'films-4k' },
    })
  })

  describe('annonces de tracker', () => {
    const trackerSnapshot = () =>
      configSnapshot({
        lists: {
          trackers: [
            {
              itemId: 'tracker-a',
              element: { key: 'tracker-a', announce: null, aliases: ['ta'] },
              origin: 'added',
              drift: false,
            },
          ],
        },
      })

    async function saveTrackerWithAnnounce(announceText: string): Promise<FakeCall | undefined> {
      const { wrapper, calls } = await mountView({
        'GET /api/config': trackerSnapshot(),
        'PUT /api/config/lists/{list}/{itemId}': trackerSnapshot(),
      })
      await wrapper.get('[data-testid="edit-item-trackers-tracker-a"]').trigger('click')
      await flushPromises()
      const announceField = bodyElement<HTMLTextAreaElement>('config-field-announce')!
      expect(announceField.tagName).toBe('TEXTAREA')
      expect(announceField.value).toBe('')
      expect(announceField.dataset.masked).toBe('true')
      announceField.value = announceText
      announceField.dispatchEvent(new Event('input'))
      await clickInBody('config-form-submit')
      return writeCalls(calls)[0]
    }

    it("ConfigView n'envoie pas une annonce de tracker laissée vide", async () => {
      const valeurAttendue = { element: { key: 'tracker-a', aliases: ['ta'] } }

      const valeurObtenue = (await saveTrackerWithAnnounce(''))?.body

      expect(valeurObtenue).toEqual(valeurAttendue)
    })

    it('ConfigView envoie les annonces de tracker en tableau, une par ligne', async () => {
      const valeurAttendue = {
        element: {
          key: 'tracker-a',
          announce: [
            'https://t.example.com/announce/fake-0000',
            'udp://t.example.com:6969/announce',
          ],
          aliases: ['ta'],
        },
      }

      const written = await saveTrackerWithAnnounce(
        '  https://t.example.com/announce/fake-0000 \n\nudp://t.example.com:6969/announce\n',
      )

      expect(written?.path).toBe('/api/config/lists/trackers/tracker-a')
      expect(written?.body).toEqual(valeurAttendue)
    })

    it('ConfigView révèle une annonce masquée à la demande', async () => {
      await mountView({ 'GET /api/config': trackerSnapshot() })
      mounted[0]!.get('[data-testid="edit-item-trackers-tracker-a"]').trigger('click')
      await flushPromises()

      await clickInBody('config-field-announce-reveal')

      expect(bodyElement('config-field-announce')?.dataset.masked).toBeUndefined()
    })
  })

  it('ConfigView montre le bandeau de redémarrage après une écriture', async () => {
    const { wrapper, calls } = await mountView({
      'GET /api/config': configSnapshot(),
      'PUT /api/config/settings/{key}': configSnapshot({ restartRequired: true }),
    })
    expect(wrapper.find('[data-testid="config-restart"]').exists()).toBe(false)

    await wrapper.get('[data-testid="edit-setting-linkType"]').trigger('click')
    await flushPromises()
    await clickInBody('config-form-submit')

    expect(writeCalls(calls).map((call) => call.body)).toEqual([{ value: 'symlink' }])
    expect(wrapper.get('[data-testid="config-restart"]').text()).toContain('Redémarrez')
  })

  it('ConfigView affiche le rechargement en attente quand reloadPending est vrai', async () => {
    const { wrapper, calls } = await mountView({
      'GET /api/config': configSnapshot(),
      'PUT /api/config/settings/{key}': configSnapshot({ reloadPending: true }),
    })
    await wrapper.get('[data-testid="edit-setting-linkType"]').trigger('click')
    await flushPromises()
    await clickInBody('config-form-submit')

    expect(writeCalls(calls)).toHaveLength(1)
    expect(wrapper.get('[data-testid="config-reload-pending"]').text()).toContain('Rechargement')
    expect(wrapper.find('[data-testid="config-restart"]').exists()).toBe(false)
  })

  it('ConfigView affiche l’erreur de rechargement', async () => {
    const { wrapper } = await mountView({
      'GET /api/config': configSnapshot({ reloadError: 'bind: address already in use' }),
    })

    const valeurObtenue = wrapper.get('[data-testid="config-reload-error"]').text()
    expect(valeurObtenue).toContain('bind: address already in use')
    expect(wrapper.find('[data-testid="config-reload-pending"]').exists()).toBe(false)
  })

  it('ConfigView n’affiche plus le message de redémarrage quand reloadPending est vrai', async () => {
    const { wrapper } = await mountView({
      'GET /api/config': configSnapshot({ reloadPending: true, restartRequired: false }),
    })

    expect(wrapper.find('[data-testid="config-restart"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="config-reload-pending"]').exists()).toBe(true)
  })

  it('ConfigView remplace le rechargement en attente par l’erreur après une coupure', async () => {
    vi.useFakeTimers()
    try {
      let getCount = 0
      const { wrapper } = await mountView({
        'GET /api/config': () => {
          getCount += 1
          if (getCount === 1) return configSnapshot()
          if (getCount === 2) return failure(503, 'unavailable')
          return configSnapshot({ reloadError: 'bind: address already in use' })
        },
        'PUT /api/config/settings/{key}': configSnapshot({ reloadPending: true }),
      })
      await wrapper.get('[data-testid="edit-setting-linkType"]').trigger('click')
      await flushPromises()
      await clickInBody('config-form-submit')
      expect(wrapper.find('[data-testid="config-reload-pending"]').exists()).toBe(true)

      await vi.advanceTimersByTimeAsync(1000)
      expect(wrapper.find('[data-testid="config-reload-pending"]').exists()).toBe(true)
      expect(wrapper.text()).not.toContain('Impossible de charger la configuration.')

      await vi.advanceTimersByTimeAsync(1000)
      expect(wrapper.find('[data-testid="config-reload-pending"]').exists()).toBe(false)
      expect(wrapper.get('[data-testid="config-reload-error"]').text()).toContain(
        'address already in use',
      )
    } finally {
      vi.useRealTimers()
    }
  })

  it('ConfigView garde le rechargement en attente pendant un long job puis le retire', async () => {
    vi.useFakeTimers()
    try {
      let getCount = 0
      const { wrapper } = await mountView({
        'GET /api/config': () => {
          getCount += 1
          if (getCount === 1) return configSnapshot()
          if (getCount <= 31) return configSnapshot({ reloadPending: true })
          return configSnapshot()
        },
        'PUT /api/config/settings/{key}': configSnapshot({ reloadPending: true }),
      })
      await wrapper.get('[data-testid="edit-setting-linkType"]').trigger('click')
      await flushPromises()
      await clickInBody('config-form-submit')

      await vi.advanceTimersByTimeAsync(90_000)
      expect(getCount).toBeGreaterThan(16)
      expect(wrapper.find('[data-testid="config-reload-pending"]').exists()).toBe(true)
      expect(wrapper.find('[data-testid="config-reload-unknown"]').exists()).toBe(false)

      await vi.advanceTimersByTimeAsync(120_000)
      const valeurAttendue = false
      const valeurObtenue = wrapper.find('[data-testid="config-reload-pending"]').exists()
      expect(valeurObtenue).toBe(valeurAttendue)
      expect(wrapper.find('[data-testid="config-reload-unknown"]').exists()).toBe(false)
    } finally {
      vi.useRealTimers()
    }
  })

  it('ConfigView signale un état inconnu après trop d’échecs consécutifs', async () => {
    vi.useFakeTimers()
    try {
      let getCount = 0
      const { wrapper } = await mountView({
        'GET /api/config': () => {
          getCount += 1
          return getCount === 1 ? configSnapshot() : failure(503, 'unavailable')
        },
        'PUT /api/config/settings/{key}': configSnapshot({ reloadPending: true }),
      })
      await wrapper.get('[data-testid="edit-setting-linkType"]').trigger('click')
      await flushPromises()
      await clickInBody('config-form-submit')

      await vi.advanceTimersByTimeAsync(60_000)

      const valeurAttendue = 'Rechargez la page'
      const valeurObtenue = wrapper.get('[data-testid="config-reload-unknown"]').text()
      expect(valeurObtenue).toContain(valeurAttendue)
      expect(wrapper.find('[data-testid="config-reload-pending"]').exists()).toBe(false)
    } finally {
      vi.useRealTimers()
    }
  })

  it('ConfigView signale un élément orphelin', async () => {
    const { wrapper, calls } = await mountView({
      'GET /api/config': configSnapshot({
        orphans: [{ List: 'torrentClients', ItemID: ORPHAN_ID }],
      }),
      'POST /api/config/lists/{list}/{itemId}/unset': configSnapshot(),
    })

    const orphanRow = wrapper.get(`tr[data-row-key="torrentClients:${ORPHAN_ID}"]`)
    expect(orphanRow.get('[data-testid="config-orphan"]').text()).toBe('Orphelin')
    expect(
      wrapper
        .get(`tr[data-row-key="torrentClients:${CLIENT_ID}"] [data-testid="config-drift"]`)
        .text(),
    ).toBe('Dérive')

    await orphanRow
      .get(`[data-testid="delete-orphan-torrentClients-${ORPHAN_ID}"]`)
      .trigger('click')
    await flushPromises()
    await clickInBody('confirm-dialog-confirm')

    expect(writeCalls(calls).map((call) => `${call.method} ${call.path}`)).toEqual([
      'POST /api/config/lists/torrentClients/http%3A%2F%2Fgone.example.com%3A8080/unset',
    ])
  })

  it('ConfigView revient à cross-seed par la route unset avec un identifiant encodé', async () => {
    const { wrapper, calls } = await mountView({
      'GET /api/config': configSnapshot(),
      'POST /api/config/lists/{list}/{itemId}/unset': configSnapshot(),
      'DELETE /api/config/settings/{key}': configSnapshot(),
    })
    expect(wrapper.find('[data-testid="unset-item-linkDirs-/data/a"]').exists()).toBe(false)

    await wrapper.get(`[data-testid="unset-item-torrentClients-${CLIENT_ID}"]`).trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="unset-setting-language"]').trigger('click')
    await flushPromises()

    expect(writeCalls(calls).map((call) => `${call.method} ${call.path}`)).toEqual([
      `POST /api/config/lists/torrentClients/${ENCODED_CLIENT_ID}/unset`,
      'DELETE /api/config/settings/language',
    ])
  })

  describe('suppression selon l’origine', () => {
    const removalRoutes = {
      'GET /api/config': configSnapshot(),
      'POST /api/config/lists/{list}/{itemId}/unset': configSnapshot(),
      'DELETE /api/config/lists/{list}/{itemId}': configSnapshot(),
    }

    async function removeItem(listName: string, itemId: string) {
      const { wrapper, calls } = await mountView(removalRoutes)
      await wrapper.get(`[data-testid="delete-item-${listName}-${itemId}"]`).trigger('click')
      await flushPromises()
      const description = document.body.textContent ?? ''
      await clickInBody('confirm-dialog-confirm')
      return { description, writes: writeCalls(calls).map((call) => `${call.method} ${call.path}`) }
    }

    it('ConfigView rend la valeur cross-seed quand on supprime une surcharge', async () => {
      const { description, writes } = await removeItem('torrentClients', CLIENT_ID)

      expect(writes).toEqual([`POST /api/config/lists/torrentClients/${ENCODED_CLIENT_ID}/unset`])
      expect(description).toContain('valeur cross-seed')
    })

    it('ConfigView masque un élément cross-seed pur à la suppression', async () => {
      const { writes } = await removeItem('linkDirs', '/data/a')

      expect(writes).toEqual(['DELETE /api/config/lists/linkDirs/%2Fdata%2Fa'])
    })

    it('ConfigView supprime un ajout à la main', async () => {
      const { writes } = await removeItem('linkDirs', '/data/b')

      expect(writes).toEqual(['DELETE /api/config/lists/linkDirs/%2Fdata%2Fb'])
    })
  })

  it('ConfigView affiche le message dédié quand la clé de scellement manque', async () => {
    const { wrapper } = await mountView({
      'GET /api/config': configSnapshot(),
      'PUT /api/config/settings/{key}': () => failure(409, 'secret_key_missing'),
    })

    await wrapper.get('[data-testid="edit-setting-prowlarr"]').trigger('click')
    await flushPromises()
    const secretInput = bodyElement<HTMLInputElement>('config-field-prowlarr')!
    secretInput.value = 'http://prowlarr.example.com/?apikey=dummy'
    secretInput.dispatchEvent(new Event('input'))
    await clickInBody('config-form-submit')

    expect(toastError).toHaveBeenCalledTimes(1)
    expect(String(toastError.mock.calls[0]?.[0])).toContain('NECROMANCIARR_SECRET_KEY')
    expect(String(toastError.mock.calls[0]?.[0])).not.toContain('dummy')
  })

  it("ConfigView n'expose pas un secret comme un mot de passe au gestionnaire du navigateur", async () => {
    const { wrapper } = await mountView({ 'GET /api/config': configSnapshot() })

    await wrapper.get('[data-testid="edit-setting-prowlarr"]').trigger('click')
    await flushPromises()
    const champSecret = bodyElement<HTMLInputElement>('config-field-prowlarr')

    expect(champSecret?.type).toBe('text')
    expect(champSecret?.autocomplete).toBe('off')
    expect(champSecret?.dataset.masked).toBe('true')
    expect(champSecret?.getAttribute('data-1p-ignore')).toBe('true')
  })

  it('ConfigView affiche un secret en clair quand on clique sur Afficher', async () => {
    const { wrapper } = await mountView({ 'GET /api/config': configSnapshot() })

    await wrapper.get('[data-testid="edit-setting-prowlarr"]').trigger('click')
    await flushPromises()
    const champSecret = bodyElement<HTMLInputElement>('config-field-prowlarr')
    expect(champSecret?.dataset.masked).toBe('true')

    bodyElement<HTMLButtonElement>('config-field-prowlarr-reveal')?.click()
    await flushPromises()

    expect(bodyElement<HTMLInputElement>('config-field-prowlarr')?.dataset.masked).toBeUndefined()
  })

  it('ConfigView garde le dialogue ouvert et montre la raison du refus', async () => {
    const refusalDetail = 'configuration refused: torrentClients: missing url'
    let refusesTheWrite = true
    const { wrapper } = await mountView({
      'GET /api/config': configSnapshot(),
      'PUT /api/config/settings/{key}': () =>
        refusesTheWrite
          ? new Response(
              JSON.stringify({ error: { code: 'usage', message: 'x', detail: refusalDetail } }),
              { status: 400 },
            )
          : configSnapshot(),
    })

    await wrapper.get('[data-testid="edit-setting-prowlarr"]').trigger('click')
    await flushPromises()
    const secretInput = bodyElement<HTMLInputElement>('config-field-prowlarr')!
    secretInput.value = 'http://prowlarr.example.com/?apikey=dummy'
    secretInput.dispatchEvent(new Event('input'))
    await clickInBody('config-form-submit')

    expect(toastError).toHaveBeenCalledWith(expect.any(String), { description: refusalDetail })
    expect(bodyElement<HTMLInputElement>('config-field-prowlarr')?.value).toBe(
      'http://prowlarr.example.com/?apikey=dummy',
    )

    refusesTheWrite = false
    await clickInBody('config-form-submit')

    expect(bodyElement('config-form-submit')).toBeNull()
  })

  describe('formulaires typés', () => {
    const settingsWith = (key: string, setting: Partial<ConfigSetting>): ConfigSnapshot =>
      configSnapshot({
        settings: {
          [key]: {
            value: null,
            origin: 'default',
            locked: false,
            secret: false,
            set: false,
            ...setting,
          },
        },
      })

    async function saveSetting(snapshot: ConfigSnapshot, key: string, edit: () => Promise<void>) {
      const { wrapper, calls } = await mountView({
        'GET /api/config': snapshot,
        'PUT /api/config/settings/{key}': snapshot,
      })
      await wrapper.get(`[data-testid="edit-setting-${key}"]`).trigger('click')
      await flushPromises()
      await edit()
      await clickInBody('config-form-submit')
      return writeCalls(calls)[0]
    }

    const setField = async (testId: string, value: string) => {
      const field = bodyElement<HTMLInputElement>(testId)!
      field.value = value
      field.dispatchEvent(new Event(field.tagName === 'SELECT' ? 'change' : 'input'))
      await flushPromises()
    }

    it('ConfigView propose une liste de choix pour un réglage à valeurs fixes', async () => {
      const snapshot = settingsWith('crossSeedMode', {
        value: 'auto',
        origin: 'crossseed',
        set: true,
      })

      const written = await saveSetting(snapshot, 'crossSeedMode', async () => {
        const select = bodyElement<HTMLSelectElement>('config-field-crossSeedMode')!
        expect(select.tagName).toBe('SELECT')
        expect(Array.from(select.options).map((option) => option.value)).toEqual([
          '',
          'auto',
          'delegate',
          'native',
          'off',
        ])
        await setField('config-field-crossSeedMode', 'native')
      })

      expect(written?.body).toEqual({ value: 'native' })
    })

    it('ConfigView offers fast and full as the only verifyMode values', async () => {
      const snapshot = settingsWith('verifyMode', { value: 'fast', origin: 'default' })

      await saveSetting(snapshot, 'verifyMode', async () => {
        const select = bodyElement<HTMLSelectElement>('config-field-verifyMode')!
        expect(select.tagName).toBe('SELECT')
        expect(Array.from(select.options).map((option) => option.value)).toEqual([
          '',
          'fast',
          'full',
        ])
      })
    })

    it('ConfigView édite la déduplication par champs et convertit la durée', async () => {
      const dedupe = {
        torrentRoots: ['/data/torrents'],
        kinds: ['symlink'],
        relativeSymlinks: true,
        minFileAge: 600_000_000_000,
        recheckAfter: false,
        verify: 'auto',
      }

      const written = await saveSetting(
        settingsWith('dedupe', { value: dedupe, origin: 'override', set: true }),
        'dedupe',
        async () => {
          expect(bodyElement<HTMLInputElement>('config-field-dedupe.minFileAge')?.value).toBe('10m')
          expect(bodyElement<HTMLInputElement>('config-field-dedupe.kinds.symlink')?.checked).toBe(
            true,
          )
          await setField('config-field-dedupe.verify', 'hash')
          bodyElement<HTMLInputElement>('config-field-dedupe.kinds.hardlink')!.click()
          await flushPromises()
        },
      )

      expect(written?.body).toEqual({
        value: {
          torrentRoots: ['/data/torrents'],
          kinds: ['symlink', 'hardlink'],
          relativeSymlinks: true,
          minFileAge: '10m',
          recheckAfter: false,
          verify: 'hash',
        },
      })
    })

    it('ConfigView édite les correspondances de chemins en tableau', async () => {
      const mappings = [{ from: '/home/u/media', to: '/data/media' }]

      const written = await saveSetting(
        settingsWith('pathMappings', { value: mappings, origin: 'override', set: true }),
        'pathMappings',
        async () => {
          await clickInBody('config-field-pathMappings.add')
          await setField('config-field-pathMappings.1.from', '/home/u/tv')
          await setField('config-field-pathMappings.1.to', '/data/tv')
        },
      )

      expect(written?.body).toEqual({
        value: [
          { from: '/home/u/media', to: '/data/media' },
          { from: '/home/u/tv', to: '/data/tv' },
        ],
      })
    })

    it('ConfigView affiche les champs du type de fournisseur choisi', async () => {
      const { wrapper } = await mountView({
        'GET /api/config': configSnapshot({ lists: { fsProviders: [] } }),
      })
      await wrapper.get('[data-testid="add-item-fsProviders"]').trigger('click')
      await flushPromises()

      await setField('config-field-type', 'rclone')
      expect(bodyElement('config-field-rc')).not.toBeNull()
      expect(bodyElement('config-field-address')).toBeNull()

      await setField('config-field-type', 'sftp')
      expect(bodyElement('config-field-address')).not.toBeNull()
      expect(bodyElement('config-field-rc')).toBeNull()
    })

    it("ConfigView déduit l'identifiant de l'URL saisie tant qu'il n'est pas modifié", async () => {
      const { wrapper } = await mountView({
        'GET /api/config': configSnapshot({ lists: { torrentClients: [] } }),
      })
      await wrapper.get('[data-testid="add-item-torrentClients"]').trigger('click')
      await flushPromises()

      await setField(
        'config-field-url',
        'HTTP://alice:dummy@Qbittorrent.example.com:80/api?apikey=dummy',
      )
      expect(bodyElement<HTMLInputElement>('config-item-id')?.value).toBe(
        'http://qbittorrent.example.com',
      )

      await setField('config-item-id', 'http://qbittorrent.example.com:8080#2')
      await setField('config-field-url', 'http://other.example.com:8080')
      expect(bodyElement<HTMLInputElement>('config-item-id')?.value).toBe(
        'http://qbittorrent.example.com:8080#2',
      )
    })

    it('ConfigView ajoute un tracker avec ses annonces en tableau et sans champ vide', async () => {
      const { wrapper, calls } = await mountView({
        'GET /api/config': configSnapshot({ lists: { trackers: [] } }),
        'PUT /api/config/lists/{list}/{itemId}': configSnapshot(),
      })
      await wrapper.get('[data-testid="add-item-trackers"]').trigger('click')
      await flushPromises()

      await setField('config-item-id', 'tracker-a')
      await setField('config-field-key', 'tracker-a')
      await setField(
        'config-field-announce',
        'https://a.example.com/announce\nhttps://b.example.com/announce',
      )
      await clickInBody('config-form-submit')

      expect(writeCalls(calls)[0]?.body).toEqual({
        element: {
          key: 'tracker-a',
          announce: ['https://a.example.com/announce', 'https://b.example.com/announce'],
        },
      })
    })

    it('ConfigView saisit les montages rclone en paires dossier local / cible', async () => {
      const snapshot = configSnapshot({
        lists: {
          fsProviders: [
            {
              itemId: 'icue',
              element: {
                type: 'rclone',
                name: 'icue',
                mounts: ['/mnt/ICUE=icue:medias/a=b'],
                rc: null,
              },
              origin: 'added',
              drift: false,
            },
          ],
        },
      })
      const { wrapper, calls } = await mountView({
        'GET /api/config': snapshot,
        'PUT /api/config/lists/{list}/{itemId}': snapshot,
      })
      await wrapper.get('[data-testid="edit-item-fsProviders-icue"]').trigger('click')
      await flushPromises()

      expect(bodyElement<HTMLInputElement>('config-field-mounts.0.localPath')?.value).toBe(
        '/mnt/ICUE',
      )
      expect(bodyElement<HTMLInputElement>('config-field-mounts.0.target')?.value).toBe(
        'icue:medias/a=b',
      )
      await clickInBody('config-field-mounts.add')
      await setField('config-field-mounts.1.localPath', '/mnt/autre')
      await setField('config-field-mounts.1.target', 'autre:dossier')
      await clickInBody('config-form-submit')

      expect(writeCalls(calls)[0]?.body).toEqual({
        element: {
          type: 'rclone',
          name: 'icue',
          mounts: ['/mnt/ICUE=icue:medias/a=b', '/mnt/autre=autre:dossier'],
        },
      })
    })

    it('ConfigView ne propose pas de montages pour un fournisseur sftp', async () => {
      const { wrapper } = await mountView({
        'GET /api/config': configSnapshot({ lists: { fsProviders: [] } }),
      })
      await wrapper.get('[data-testid="add-item-fsProviders"]').trigger('click')
      await flushPromises()

      await setField('config-field-type', 'sftp')

      expect(bodyElement('config-field-mounts.add')).toBeNull()
      expect(bodyElement('config-field-address')).not.toBeNull()
    })

    it("ConfigView n'affiche aucun JSON brut pour ajouter à une liste vide", async () => {
      const { wrapper } = await mountView({
        'GET /api/config': configSnapshot({ lists: { torznab: [] } }),
      })

      await wrapper.get('[data-testid="add-item-torznab"]').trigger('click')
      await flushPromises()

      expect(bodyElement('config-field-url')).not.toBeNull()
      expect(bodyElement('config-field-name')).not.toBeNull()
      expect(bodyElement('config-field-maxQueriesPerDay')).not.toBeNull()
      expect(document.body.querySelector('textarea')).toBeNull()
      expect(document.body.textContent).not.toContain('objet JSON')
    })
  })

  it("ConfigView affiche l'URL d'un élément en clair dans la liste", async () => {
    const { wrapper } = await mountView({ 'GET /api/config': configSnapshot() })

    const valeurObtenue = wrapper.get(`tr[data-row-key="torrentClients:${CLIENT_ID}"]`).text()

    expect(valeurObtenue).toContain(CLIENT_ID)
  })

  it("ConfigView explique le segment {proxyKey} dans l'aide de l'URL", async () => {
    const { wrapper } = await mountView({ 'GET /api/config': configSnapshot() })
    await wrapper.get(`[data-testid="edit-item-torrentClients-${CLIENT_ID}"]`).trigger('click')
    await flushPromises()

    const valeurObtenue = document.body.textContent

    expect(valeurObtenue).toContain('{proxyKey}')
  })

  it("ConfigView ajoute un indexeur Torznab avec l'URL en clair et la clé à part", async () => {
    const { wrapper, calls } = await mountView({
      'GET /api/config': configSnapshot({ lists: { torznab: [] } }),
      'PUT /api/config/lists/{list}/{itemId}': configSnapshot(),
    })
    await wrapper.get('[data-testid="add-item-torznab"]').trigger('click')
    await flushPromises()
    const fill = async (testId: string, value: string) => {
      const field = bodyElement<HTMLInputElement>(testId)!
      field.value = value
      field.dispatchEvent(new Event('input'))
      await flushPromises()
    }

    expect(bodyElement<HTMLInputElement>('config-field-url')?.type).toBe('text')
    expect(bodyElement<HTMLInputElement>('config-field-apiKey')?.dataset.masked).toBe('true')
    await fill('config-field-name', 'idx')
    await fill('config-field-url', 'https://indexer.example.com/api/v1/12')
    await fill('config-field-apiKey', 'dummy-indexer-key')
    await clickInBody('config-form-submit')

    const [written] = writeCalls(calls)
    expect(written?.path).toBe('/api/config/lists/torznab/https%3A%2F%2Findexer.example.com')
    expect(written?.body).toEqual({
      element: {
        name: 'idx',
        url: 'https://indexer.example.com/api/v1/12',
        apiKey: 'dummy-indexer-key',
      },
    })
  })

  it('ConfigView efface la saisie, secrets compris, quand le dialogue est annulé', async () => {
    const { wrapper } = await mountView({ 'GET /api/config': configSnapshot() })
    await wrapper.get(`[data-testid="edit-item-torrentClients-${CLIENT_ID}"]`).trigger('click')
    await flushPromises()
    const secretInput = bodyElement<HTMLInputElement>('config-field-password')!
    secretInput.value = 'dummy-secret-value'
    secretInput.dispatchEvent(new Event('input'))
    await flushPromises()

    bodyElement<HTMLButtonElement>('config-form-cancel')?.click()
    await flushPromises()

    const dialog = wrapper.findComponent({ name: 'ConfigEditDialog' })
    const valeurObtenue = JSON.stringify(dialog.vm.$.setupState.editedFields)
    expect(valeurObtenue).toBe('[]')
  })

  it('ConfigView affiche une configuration vide sans erreur', async () => {
    const { wrapper } = await mountView({
      'GET /api/config': { settings: {}, lists: null, orphans: null, restartRequired: false },
    })

    expect(wrapper.text()).toContain('Aucun réglage.')
    expect(wrapper.text()).toContain('Aucun élément.')
    expect(wrapper.find('[data-testid="add-item-torrentClients"]').exists()).toBe(true)
  })
})
