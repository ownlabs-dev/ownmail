import { describe, expect, it } from 'vitest'
import type { PanelModule } from '../modules/types.ts'
import { modules } from '../modules/registry.ts'
import { moduleFor, modulesFor, routeFor } from './modules.ts'

const page = () => Promise.resolve(() => null)
const icon = () => null
const domains: PanelModule = { id: 'domains', label: 'Domains', basePath: '/domains', icon, group: 'main', page }
const settings: PanelModule = { id: 'settings', label: 'Settings', basePath: '/settings', icon, group: 'server', page }

describe('moduleFor', () => {
  it('finds the module of the first segment and passes the rest on', () => {
    expect(moduleFor([domains, settings], ['domains', 'example.com'])).toEqual({ module: domains, rest: ['example.com'] })
  })

  it('finds nothing for unknown addresses', () => {
    expect(moduleFor([domains, settings], ['sites'])).toBeNull()
    expect(moduleFor([domains, settings], [])).toBeNull()
  })
})

describe('registry', () => {
  it('gives every module its own address', () => {
    const paths = modules.map((module) => module.basePath)
    expect(new Set(paths).size).toBe(paths.length)
  })
})

describe('modulesFor', () => {
  it('leaves the pages about the server itself out for an administrator of some domains', () => {
    const ids = (all: boolean) => modulesFor(modules, { all_domains: all }).map((module) => module.id)
    expect(ids(true)).toEqual(modules.map((module) => module.id))
    expect(ids(false)).toEqual(['domains', 'organisations', 'queue', 'tokens'])
  })
})

describe('routeFor', () => {
  const admins: PanelModule = { id: 'admins', label: 'Administrators', basePath: '/admins', icon, group: 'server', wholeServer: true, ownPages: ['two-factor', 'notices'], page }
  const all = [domains, admins]

  it('opens an area about the server only for an administrator of the whole server', () => {
    expect(routeFor(all, ['admins'], { all_domains: true })).toEqual({ module: admins, rest: [] })
    expect(routeFor(all, ['admins'], { all_domains: false })).toBeNull()
    expect(routeFor(all, ['admins', 'other'], { all_domains: false })).toBeNull()
  })

  it('opens the pages about their own account for every administrator', () => {
    expect(routeFor(all, ['admins', 'two-factor'], { all_domains: false })).toEqual({ module: admins, rest: ['two-factor'] })
    expect(routeFor(all, ['admins', 'notices'], { all_domains: false })).toEqual({ module: admins, rest: ['notices'] })
    expect(routeFor(all, ['domains'], { all_domains: false })).toEqual({ module: domains, rest: [] })
  })
})
