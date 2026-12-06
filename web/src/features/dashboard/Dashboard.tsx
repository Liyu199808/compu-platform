/**
 * T3 占位文件：合并后 web/src/features/dashboard/** 归 T5 所有。
 * 契约：AppShell 以 <Dashboard /> 无 props 渲染；T5 可直接替换本文件内容。
 */
export function Dashboard() {
  return (
    <section className="panel" aria-labelledby="dashboard-title">
      <h2 className="panel__title" id="dashboard-title">
        仪表盘
      </h2>
      <p className="panel__placeholder">仪表盘将在后续任务（T5）中接入。</p>
    </section>
  )
}
