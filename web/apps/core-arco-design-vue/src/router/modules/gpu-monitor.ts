import type { RouteRecordRaw } from 'vue-router'

const routes: RouteRecordRaw = {
  path: '/gpu-monitor',
  component: () => import('@/layouts/index.vue'),
  name: 'gpuMonitor',
  meta: {
    title: 'menu.gpuMonitor',
    icon: 'i-lucide:gpu',
    auth: ['dashboard:read'],
  },
  children: [
    {
      path: '',
      name: 'gpuMonitorIndex',
      component: () => import('@/views/gpu-monitor/index.vue'),
      meta: {
        title: 'menu.gpuMonitor',
        menu: false,
      },
    },
  ],
}

export default routes
