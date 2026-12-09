import { createFileRoute } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'

import { requireRole } from '@/lib/guards'

export const Route = createFileRoute('/_app/admin/system-logs')({
  beforeLoad: ({ context }) => requireRole(context.user, 'ADMIN'),
  component: SystemLogs,
})

function SystemLogs() {
  const { t } = useTranslation()

  return (
    <iframe
      title={t('nav.systemLogs')}
      src="/api/v1/system-logs/viewer"
      className="block h-full min-h-[32rem] w-full rounded-md border"
    />
  )
}
