import { createRouter, createWebHistory } from 'vue-router'
import OverviewPage from './features/overview/OverviewPage.vue'
import RecordsPage from './features/records/RecordsPage.vue'
import QueriesPage from './features/queries/QueriesPage.vue'
import LookupPage from './features/lookup/LookupPage.vue'
import SettingsPage from './features/settings/SettingsPage.vue'
import NotFoundPage from './components/NotFoundPage.vue'

declare module 'vue-router' {
  interface RouteMeta {
    title: string
    /** Whether the page shows time-windowed data and so carries ?range= across navigation. */
    ranged?: boolean
  }
}

// Every page has its own path, and each page keeps its filters in the query
// string, so any view can be bookmarked, reloaded or pasted to a colleague.
export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', name: 'overview', component: OverviewPage, meta: { title: 'Overview', ranged: true } },
    { path: '/records', name: 'records', component: RecordsPage, meta: { title: 'DNS Records' } },
    { path: '/queries', name: 'queries', component: QueriesPage, meta: { title: 'Query Logs', ranged: true } },
    { path: '/lookup', name: 'lookup', component: LookupPage, meta: { title: 'Lookup' } },
    { path: '/settings/:section?', name: 'settings', component: SettingsPage, meta: { title: 'Settings' } },
    { path: '/:pathMatch(.*)*', name: 'not-found', component: NotFoundPage, meta: { title: 'Not found' } }
  ],
  scrollBehavior: (to, from, saved) => saved ?? (to.path === from.path ? undefined : { top: 0 })
})

router.afterEach(to => {
  document.title = to.meta.title + ' · QuillDNS'
})
