import ConfirmationService from 'primevue/confirmationservice'
import { ru } from 'primelocale/js/ru.js'
import { createApp } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import App from './App.vue'
import Workspace from './Workspace.vue'
import PrimeVue from 'primevue/config'
import Aura from '@primeuix/themes/aura'
import ToastService from 'primevue/toastservice'
import './style.css'

const router = createRouter({
  history: createWebHistory(new URL(document.baseURI).pathname),
  scrollBehavior: (_, __, saved) => saved ?? { top: 0 },
  routes: [
    { path: '/', name: 'overview', component: Workspace },
    { path: '/configs', name: 'configs', component: Workspace },
    { path: '/user-configs', name: 'clients', component: Workspace },
    { path: '/logs', name: 'logs', component: Workspace },
    { path: '/servers', name: 'servers', component: Workspace },
    { path: '/users', name: 'users', component: Workspace },
    { path: '/settings', name: 'settings', component: Workspace },
    { path: '/:pathMatch(.*)*', redirect: '/' },
  ],
})

document.documentElement.classList.add('app-dark')
createApp(App)
  .use(PrimeVue, {
    theme: { preset: Aura, options: { darkModeSelector: '.app-dark', cssLayer: { name: 'primevue', order: 'theme, base, primevue, components, utilities' } } },
    locale: { ...ru, emptyMessage: 'Нет записей', emptyFilterMessage: 'Нет совпадений', aria: { ...ru.aria, close: 'Закрыть' } },
  })
  .use(ToastService)
  .use(ConfirmationService)
  .use(router)
  .mount('#app')

