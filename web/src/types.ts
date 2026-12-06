export type Role = 'USER' | 'ADMIN'

/** DESIGN §7.1：GET /api/auth/me 返回的扁平用户对象。 */
export interface AuthUser {
  id: string
  username: string
  role: Role
  email: string | null
  email_notify: boolean
}
