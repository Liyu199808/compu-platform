import { expect, test } from '@playwright/test'

test('注册 → 提交任务 → 自动完成 → 节点弹窗', async ({ page }) => {
  const username = `e2e_${Date.now().toString(36)}`

  await page.goto('/')
  await page.locator('.auth__tab', { hasText: '注册' }).click()
  await page.getByLabel('用户名').fill(username)
  await page.getByLabel('密码').fill('password123')
  await page.locator('form').getByRole('button', { name: '注册' }).click()

  await expect(page.getByRole('heading', { name: '仪表盘' })).toBeVisible()

  // 9 个节点触发“重点节点 + 查看全部”布局。
  await expect(page.getByRole('button', { name: /查看全部 9 个节点/ })).toBeVisible()

  await page.getByLabel('任务名称').fill('e2e-task')
  await page.getByLabel('GPU 数量').fill('1')
  await page.getByLabel('运行时长（秒，可选）').fill('2')
  await page.getByRole('button', { name: '提交任务' }).click()
  await expect(page.getByText('任务已提交')).toBeVisible()

  // 2 秒任务由 executor 自动完成；SSE 刷新后出现完成提醒。
  await expect(page.getByText('任务「e2e-task」已完成')).toBeVisible({ timeout: 20_000 })

  await page.getByRole('tab', { name: /已完成/ }).click()
  await expect(page.getByRole('cell', { name: 'e2e-task' })).toBeVisible({ timeout: 20_000 })

  await page.getByRole('button', { name: /查看全部 9 个节点/ }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByRole('heading', { name: '全部节点（9）' })).toBeVisible()
  await dialog.getByLabel('搜索节点').fill('node-09')
  await expect(dialog.getByText('匹配 1 / 共 9 个')).toBeVisible()
  await dialog.getByRole('button', { name: '关闭' }).click()
  await expect(dialog).toBeHidden()
})

test('取消任务需要二次确认', async ({ page }) => {
  const username = `e2e_cancel_${Date.now().toString(36)}`

  await page.goto('/')
  await page.locator('.auth__tab', { hasText: '注册' }).click()
  await page.getByLabel('用户名').fill(username)
  await page.getByLabel('密码').fill('password123')
  await page.locator('form').getByRole('button', { name: '注册' }).click()
  await expect(page.getByRole('heading', { name: '仪表盘' })).toBeVisible()

  await page.getByLabel('任务名称').fill('e2e-cancel')
  await page.getByLabel('GPU 数量').fill('1')
  await page.getByRole('button', { name: '提交任务' }).click()
  await expect(page.getByText('任务已提交')).toBeVisible()

  await page.getByRole('button', { name: '取消任务 e2e-cancel' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByRole('heading', { name: '取消任务' })).toBeVisible()
  await dialog.getByRole('button', { name: '确认取消' }).click()

  await expect(page.getByText('任务已取消')).toBeVisible()
  await page.getByRole('tab', { name: /已取消/ }).click()
  await expect(page.getByRole('cell', { name: 'e2e-cancel' })).toBeVisible({ timeout: 20_000 })
})
