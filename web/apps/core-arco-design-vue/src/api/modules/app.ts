import api from '../index'

// 后端契约类型（与 shared/dto 对齐）
export interface YPanelUserInfo {
  id: number
  username: string
  nickname: string
  role: 'admin' | 'user'
  roleKey: string
  permissions: string[]
  dataScope: 'all' | 'assigned'
  scopeAllNodes: boolean
  nodes: string[]
  lastLoginAt?: string | null
}

export interface YPanelLoginResp {
  token: string
  expireAt: string
  user: YPanelUserInfo
}

export default {
  // 路由表（YPanel 固定使用 frontend 模式，此存根仅为类型完备）
  routeList: async () => ({ code: 0, message: 'ok', data: [] }),

  // 登录：兼容 fa 账号字段，同时保留已认证的用户 ID。
  login: async (data: {
    account: string
    password: string
    otpCode?: string
  }) => {
    const entry = localStorage.getItem('login_entry') ?? ''
    const res = await api.post('api/v1/auth/login', {
      username: data.account,
      password: data.password,
      otpCode: data.otpCode ?? '',
    }, entry ? { headers: { 'X-Safe-Entry': entry } } : undefined)
    return {
      ...res,
      data: {
        token: res.data.token,
        userId: res.data.user.id,
        account: res.data.user.username,
        avatar: '',
        role: res.data.user.role,
      },
    }
  },

  // 权限：/auth/me 直出权限点列表（M54 RBAC，super-admin 为 ["*"]）
  permission: async () => {
    const res = await api.get('api/v1/auth/me')
    return {
      ...res,
      data: {
        permissions: res.data.permissions ?? [],
        userId: res.data.id,
      },
    }
  },

  // 修改密码
  passwordEdit: async (data: {
    password: string
    newPassword: string
  }) => {
    await api.put('api/v1/auth/password', {
      oldPassword: data.password,
      newPassword: data.newPassword,
    })
  },
}
