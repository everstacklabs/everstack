import { expect, it, vi } from 'vitest'

// The Go integration harness supplies a real, short-lived SitesService.
// Never fall back to a developer's configured API if the fixture is absent.
const origin = process.env.EVS_TEST_SITES_GATEWAY
it.skipIf(!origin)(
  'deploys and restores a build through the dashboard transport',
  async () => {
    if (!origin || !/^http:\/\/127\.0\.0\.1:\d+$/.test(origin))
      throw new Error('expected a local fixture')
    vi.stubGlobal('window', { location: new URL(origin) })
    try {
      const { getApiBaseUrl } = await import('@/lib/api-url')
      expect(getApiBaseUrl()).toBe(origin)
      const { uploadSite, inventory } = await import('./site-upload')
      const {
        listSiteVersions,
        restoreSiteVersion,
        getSite,
        deleteSiteVersion,
      } = await import('./sites')
      const slug = 'dashboard-delivery'
      const deploy = (text: string, createOnly: boolean) =>
        uploadSite(
          inventory([
            new File([text], 'index.html', { type: 'text/html' }),
            Object.defineProperty(
              new File(['body{}'], 'style.css', { type: 'text/css' }),
              'webkitRelativePath',
              { value: 'out/css/style.css' },
            ),
          ]),
          { slug, spa: true, noindex: true, createOnly },
          () => {},
          new AbortController().signal,
        )
      expect((await deploy('first build', true)).version).toBe(1)
      await expect(deploy('duplicate', true)).rejects.toThrow(/already in use/)
      expect((await deploy('second build', false)).version).toBe(2)
      expect(
        (await listSiteVersions(slug, 0)).versions.map((v) => v.version),
      ).toEqual([2, 1])
      expect(await restoreSiteVersion(slug, 1, 2)).toMatchObject({
        currentVersion: 1,
        spaFallback: true,
        access: 'noindex',
      })
      await deleteSiteVersion(slug, 2)
      expect((await listSiteVersions(slug, 0)).versions[0].deleting).toBe(true)
      expect((await getSite(slug)).currentVersion).toBe(1)
    } finally {
      vi.unstubAllGlobals()
    }
  },
)
