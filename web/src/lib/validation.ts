const USERNAME_RE = /^[a-zA-Z0-9_]+$/
const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]+$/

export function validateRequired(value: string, message: string): string | null {
  return value.trim() ? null : message
}

/** DESIGN §7.1：3–32 字符，[a-zA-Z0-9_]。 */
export function validateUsernameForRegister(value: string): string | null {
  const trimmed = value.trim()
  if (!trimmed) return '请输入用户名'
  if (trimmed.length < 3 || trimmed.length > 32) return '用户名长度需为 3–32 个字符'
  if (!USERNAME_RE.test(trimmed)) return '用户名只能包含字母、数字和下划线'
  return null
}

/** DESIGN §7.1：8–72 字节（bcrypt 上限）。中文按 UTF-8 多字节计算。 */
export function validatePasswordForRegister(value: string): string | null {
  if (!value) return '请输入密码'
  const bytes = new TextEncoder().encode(value).length
  if (bytes < 8 || bytes > 72) return '密码长度需为 8–72 字节'
  return null
}

/** DESIGN §7.1：email 可空；填了做基本格式校验。 */
export function validateEmail(value: string): string | null {
  const trimmed = value.trim()
  if (!trimmed) return null
  if (trimmed.length > 254 || !EMAIL_RE.test(trimmed)) return '邮箱格式不正确'
  return null
}
