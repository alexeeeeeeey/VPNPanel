<script setup lang="ts">
import { ref, watch } from 'vue'
import { useMediaQuery } from '@vueuse/core'
import { useRoute } from 'vue-router'
import ConfirmDialog from 'primevue/confirmdialog'
import Toast from 'primevue/toast'
import { FileJson, Files, LayoutDashboard, Logs, LogOut, Menu, Server, Settings, Users, X } from 'lucide-vue-next'

const logoutURL = new URL('logout', document.baseURI).pathname
const route = useRoute()
const compact = useMediaQuery('(max-width: 820px)')
const expanded = ref(false)
const menuButton = ref<HTMLButtonElement>()
const pages = [
  { to: '/', label: 'Обзор', icon: LayoutDashboard },
  { to: '/users', label: 'Пользователи', icon: Users },
  { to: '/configs', label: 'Конфиг Xray', icon: FileJson },
  { to: '/user-configs', label: 'Конфиги клиентов', icon: Files },
  { to: '/servers', label: 'Серверы', icon: Server },
  { to: '/logs', label: 'Логи', icon: Logs },
  { to: '/settings', label: 'Настройки', icon: Settings },
]

watch(() => route.path, path => {
  expanded.value = false
  document.title = (pages.find(page => page.to === path)?.label ?? 'Панель') + ' | VPNPanel'
}, { immediate: true })

function closeMenu() {
  expanded.value = false
  menuButton.value?.focus()
}
</script>

<template>
  <div class="shell">
    <aside class="sidebar" :class="{ expanded }" @keydown.esc="closeMenu">
      <div class="brand-row">
        <RouterLink class="brand" to="/">VPN PANEL</RouterLink>
        <button ref="menuButton" class="menu-button icon-button" type="button" aria-controls="sections"
          :aria-label="expanded ? 'Закрыть меню' : 'Открыть меню'" :aria-expanded="expanded" @click="expanded = !expanded">
          <X v-if="expanded" :size="18" /><Menu v-else :size="18" />
        </button>
      </div>
      <nav id="sections" aria-label="Разделы">
        <RouterLink v-for="page in pages" :key="page.to" :to="page.to" class="nav-item" @click="page.to === route.path && closeMenu()">
          <component :is="page.icon" :size="18" />{{ page.label }}
        </RouterLink>
      </nav>
      <form class="sidebar-logout" :action="logoutURL" method="post">
        <button class="nav-item" type="submit"><LogOut :size="18" />Выйти</button>
      </form>
    </aside>
    <main class="main"><RouterView /></main>
  </div>
  <ConfirmDialog class="confirm-action" :base-z-index="4000" />
  <Toast :position="compact ? 'bottom-right' : 'top-right'" :base-z-index="3000" />
</template>
