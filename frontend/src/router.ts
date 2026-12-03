import { createRouter, createWebHistory, type RouteRecordRaw } from 'vue-router'
import CampaignView from './views/Campaign.vue'
import HomeView from './views/Home.vue'

export const routes: RouteRecordRaw[] = [
  { path: '/', name: 'home', component: HomeView },
  { path: '/c/:id', name: 'campaign', component: CampaignView, props: true },
  { path: '/:rest(.*)*', redirect: '/' },
]

export const router = createRouter({ history: createWebHistory(), routes })
