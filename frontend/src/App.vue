<script setup lang="ts">
import ConfirmDialog from 'primevue/confirmdialog'
import Toast from 'primevue/toast'
import { FileJson, Files, LayoutDashboard, Logs, LogOut, Rss, Server, Users } from 'lucide-vue-next'

const logoutURL = new URL('logout', document.baseURI).pathname

const pages = [
  { to: '/', label: 'Обзор', icon: LayoutDashboard },
  { to: '/subscriptions', label: 'Подписки', icon: Rss },
  { to: '/configs', label: "Конфиг Xray", icon: FileJson },
  { to: "/user-configs", label: "Пользовательские конфиги", icon: Files },
  { to: '/users', label: 'Пользователи', icon: Users },
  { to: '/servers', label: 'Серверы', icon: Server },
  { to: '/logs', label: 'Логи', icon: Logs },
]
</script>

<template>
  <div class="shell">
    <aside class="sidebar">
      <RouterLink class="brand" to="/">VPN PANEL</RouterLink>
      <nav aria-label="Разделы">
        <RouterLink v-for="page in pages" :key="page.to" :to="page.to" class="nav-item">
          <component :is="page.icon" :size="18" />
          {{ page.label }}
        </RouterLink>
      </nav>
      <form class="sidebar-logout" :action="logoutURL" method="post">
        <button class="nav-item" type="submit"><LogOut :size="18" />Выйти</button>
      </form>
    </aside>
    <main class="main"><RouterView /></main>
  </div>
  <ConfirmDialog class="confirm-action" :base-z-index="4000" />
  <Toast position="top-right" :base-z-index="3000" />
</template>
