import { createFileRoute } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'
import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { RefreshCw, Search } from 'lucide-react'

import { PageHeader } from '@/components/page-header'
import { CellText, DataTable, TBody, THead, TableMessage, Td, Th, Tr } from '@/components/table'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/record-dialog'
import { Select } from '@/components/record-dialog'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { describeError } from '@/lib/errors'
import { requireRole } from '@/lib/guards'
import {
  matchSwitchNumber, useSwitch,
  type SwitchDialplanRule, type SwitchMatchResult, type SwitchRegistration,
} from '@/lib/switch'

/**
 * The switch's SIP view: who is registered, which gateways it holds, and the
 * static dialplan. Read-only on purpose; the switch's files are the source of
 * truth and this screen does not become a second writer.
 */
export const Route = createFileRoute('/_app/admin/telephony')({
  beforeLoad: ({ context }) => requireRole(context.user, 'ADMIN'),
  component: TelephonyPage,
})

function TelephonyPage() {
  const { t } = useTranslation()
  const { data, isPending, isError, error } = useSwitch()
  const queryClient = useQueryClient()
  const [context, setContext] = useState('aicc')

  return (
    <>
      <PageHeader
        title={t('switch.title')}
        description={t('switch.hint')}
        actions={
          <Button
            size="sm"
            variant="outline"
            onClick={() => queryClient.invalidateQueries({ queryKey: ['switch'] })}
          >
            <RefreshCw />
            {t('common.refresh')}
          </Button>
        }
      />

      <p className="mb-3 text-xs text-muted-foreground">{t('switch.readOnly')}</p>
      {data?.warnings && data.warnings.length > 0 && (
        <p className="mb-3 text-xs" style={{ color: 'var(--state-breach)' }}>{data.warnings.join(' · ')}</p>
      )}

      {isPending && <p className="text-sm text-muted-foreground">{t('common.loading')}</p>}
      {isError && <p className="text-sm" style={{ color: 'var(--state-breach)' }}>{describeError(error, t)}</p>}

      {data && (
        <Tabs defaultValue="registrations">
          <TabsList>
            <TabsTrigger value="registrations">{t('switch.registrations')}</TabsTrigger>
            <TabsTrigger value="gateways">{t('switch.gateways')}</TabsTrigger>
            <TabsTrigger value="dialplan">{t('switch.dialplan')}</TabsTrigger>
            <TabsTrigger value="match">{t('switch.match')}</TabsTrigger>
            <TabsTrigger value="guide">{t('switch.guide')}</TabsTrigger>
          </TabsList>

          <TabsContent value="registrations">
            <Registrations rows={data.registrations} />
          </TabsContent>
          <TabsContent value="gateways">
            <Gateways rows={data.gateways} />
          </TabsContent>
          <TabsContent value="dialplan">
            <Dialplan
              contexts={data.dialplan.contexts}
              available={data.dialplan.available}
              source={data.dialplan.source}
              warnings={data.dialplan.warnings}
              context={context}
              onContext={setContext}
            />
          </TabsContent>
          <TabsContent value="match">
            <Match />
          </TabsContent>
          <TabsContent value="guide">
            <Guide />
          </TabsContent>
        </Tabs>
      )}
    </>
  )
}

function Registrations({ rows }: { rows: SwitchRegistration[] }) {
  const { t } = useTranslation()
  return (
    <DataTable>
      <THead>
        <Th>{t('switch.extension')}</Th>
        <Th>{t('switch.profile')}</Th>
        <Th>{t('switch.agent')}</Th>
        <Th>{t('switch.contact')}</Th>
        <Th>{t('switch.address')}</Th>
        <Th>{t('switch.transport')}</Th>
        <Th>{t('switch.status')}</Th>
        <Th>{t('switch.expires')}</Th>
        <Th>{t('switch.ping')}</Th>
      </THead>
      <TBody>
        {rows.length === 0 && (
          <TableMessage colSpan={9}>{t('switch.noRegistrations')}</TableMessage>
        )}
        {rows.map((row, index) => (
          <Tr key={`${row.profile}:${row.extension}:${index}`}>
            <Td className="tabular font-medium">{row.extension}</Td>
            <Td>{row.profile}</Td>
            <Td><CellText maxWidth="max-w-48" minWidth="min-w-upto-32">{row.agent ?? '—'}</CellText></Td>
            <Td><CellText maxWidth="max-w-72" minWidth="min-w-upto-32">{row.contact ?? '—'}</CellText></Td>
            <Td className="tabular">{row.ip ? `${row.ip}:${row.port ?? ''}` : '—'}</Td>
            <Td>{row.transport ?? '—'}</Td>
            <Td>{row.status ?? '—'}</Td>
            <Td className="tabular">{row.expiresAt ?? '—'}</Td>
            <Td>
              <span className="text-xs" style={{ color: row.isReachable ? 'var(--state-available)' : 'var(--state-breach)' }}>
                {row.isReachable ? t('switch.reachable') : t('switch.unreachable')}
              </span>
            </Td>
          </Tr>
        ))}
      </TBody>
    </DataTable>
  )
}

function Gateways({ rows }: { rows: Array<{ name: string; profile: string; address?: string; state: string; isUp: boolean }> }) {
  const { t } = useTranslation()
  return (
    <DataTable>
      <THead>
        <Th>{t('switch.name')}</Th>
        <Th>{t('switch.profile')}</Th>
        <Th>{t('switch.address')}</Th>
        <Th>{t('switch.state')}</Th>
        <Th>{t('switch.available')}</Th>
      </THead>
      <TBody>
        {rows.length === 0 && (
          <TableMessage colSpan={5}>{t('switch.noGateways')}</TableMessage>
        )}
        {rows.map((row) => (
          <Tr key={`${row.profile}:${row.name}`}>
            <Td className="font-medium">{row.name}</Td>
            <Td>{row.profile}</Td>
            <Td className="tabular">{row.address ?? '—'}</Td>
            <Td>{row.state}</Td>
            <Td>
              <span style={{ color: row.isUp ? 'var(--state-available)' : 'var(--state-breach)' }}>
                {row.isUp ? t('switch.up') : t('switch.down')}
              </span>
            </Td>
          </Tr>
        ))}
      </TBody>
    </DataTable>
  )
}

function Dialplan({
  contexts, available, source, warnings, context, onContext,
}: {
  contexts: Array<{ name: string; rules: SwitchDialplanRule[] }>
  available: boolean
  source: string
  warnings: string[]
  context: string
  onContext: (value: string) => void
}) {
  const { t } = useTranslation()
  const selected = contexts.find((item) => item.name === context) ?? contexts[0]
  if (!available) {
    return (
      <p className="text-sm text-muted-foreground">
        {t('switch.dialplanUnavailable', { source })}
      </p>
    )
  }
  return (
    <>
      <div className="mb-3 flex items-center gap-2">
        <span className="text-xs text-muted-foreground">{t('switch.context')}</span>
        <Select
          value={selected?.name ?? ''}
          onChange={onContext}
          options={contexts.map((item) => ({ value: item.name, label: item.name }))}
        />
        <span className="text-xs text-muted-foreground">{source}</span>
      </div>
      {warnings.length > 0 && (
        <p className="mb-2 text-xs" style={{ color: 'var(--state-breach)' }}>{warnings.join(' · ')}</p>
      )}
      <DataTable>
        <THead>
          <Th>{t('switch.rule')}</Th>
          <Th>{t('switch.matchRule')}</Th>
          <Th>{t('switch.action')}</Th>
          <Th>{t('switch.target')}</Th>
          <Th>{t('switch.file')}</Th>
        </THead>
        <TBody>
          {(selected?.rules ?? []).map((rule) => (
            <Tr key={rule.id}>
              <Td className="font-medium">{rule.name}</Td>
              <Td>
                <div className="space-y-1 text-xs">
                  {rule.conditions.map((condition, index) => (
                    <div key={index} className="tabular">
                      {condition.field} =~ <code>{condition.expression}</code>
                    </div>
                  ))}
                </div>
              </Td>
              <Td>
                <div className="space-y-1 text-xs">
                  {rule.actions.map((action, index) => (
                    <div key={index}><code>{action.application}</code> {action.data}</div>
                  ))}
                </div>
              </Td>
              <Td>
                <span className="font-mono text-xs">{rule.targetKind}</span>
                {rule.target ? <span className="ml-1 font-mono text-xs">{rule.target}</span> : null}
                {rule.isDynamic && <div className="text-xs text-muted-foreground">{t('switch.dynamic')}</div>}
              </Td>
              <Td className="text-xs text-muted-foreground">{rule.file}</Td>
            </Tr>
          ))}
        </TBody>
      </DataTable>
    </>
  )
}

function Match() {
  const { t } = useTranslation()
  const [context, setContext] = useState<'AICC' | 'PUBLIC' | 'BOTH'>('BOTH')
  const [number, setNumber] = useState('')
  const [result, setResult] = useState<SwitchMatchResult | null>(null)
  const match = useMutation({
    mutationFn: () => matchSwitchNumber(context, number),
    onSuccess: setResult,
  })

  return (
    <div className="max-w-3xl space-y-4">
      <div className="flex flex-wrap items-end gap-2">
        <div className="w-40">
          <label className="mb-1 block text-xs text-muted-foreground">{t('switch.context')}</label>
          <Select
            value={context}
            onChange={(value) => setContext(value as 'AICC' | 'PUBLIC' | 'BOTH')}
            options={[
              { value: 'BOTH', label: t('switch.both') },
              { value: 'AICC', label: 'aicc' },
              { value: 'PUBLIC', label: 'public' },
            ]}
          />
        </div>
        <div className="flex-1">
          <label className="mb-1 block text-xs text-muted-foreground">{t('switch.number')}</label>
          <Input
            value={number}
            inputMode="numeric"
            placeholder={t('switch.numberPlaceholder')}
            onChange={(event) => setNumber(event.target.value.replace(/\D/g, ''))}
          />
        </div>
        <Button
          size="sm"
          disabled={!number || match.isPending}
          onClick={() => match.mutate()}
        >
          <Search />
          {t('switch.matchAction')}
        </Button>
      </div>
      {match.isError && <p className="text-xs" style={{ color: 'var(--state-breach)' }}>{describeError(match.error, t)}</p>}
      {result && (
        <div className="rounded-md border bg-card p-3">
          <p className="text-sm font-medium">
            {result.matched ? t('switch.matched') : t('switch.notMatched')} · <span className="font-mono">{result.number}</span>
          </p>
          {result.steps.length === 0 && <p className="mt-1 text-xs text-muted-foreground">{t('switch.noSteps')}</p>}
          <ol className="mt-2 space-y-2">
            {result.steps.map((step, index) => (
              <li key={index} className="text-sm">
                <span className="font-mono">{step.context}</span>
                {' · '}
                <span className="font-medium">{step.ruleName}</span>
                {' → '}
                <span className="font-mono">{step.targetKind}</span>
                {step.target ? <span className="ml-1 font-mono">{step.target}</span> : null}
                {step.nextContext && <span className="ml-2 text-xs text-muted-foreground">→ {step.nextContext}</span>}
                {step.note && <div className="text-xs text-muted-foreground">{step.note}</div>}
              </li>
            ))}
          </ol>
          {result.note && <p className="mt-2 text-xs text-muted-foreground">{result.note}</p>}
          <p className="mt-3 text-xs text-muted-foreground">{t('switch.legend')}</p>
        </div>
      )}
    </div>
  )
}


function Guide() {
  const { t } = useTranslation()
  const terms = [
    ['switch.termProfile', 'switch.termProfileText'],
    ['switch.termRegistration', 'switch.termRegistrationText'],
    ['switch.termContact', 'switch.termContactText'],
    ['switch.termUserAgent', 'switch.termUserAgentText'],
    ['switch.termExtension', 'switch.termExtensionText'],
    ['switch.termGateway', 'switch.termGatewayText'],
    ['switch.termDialplan', 'switch.termDialplanText'],
    ['switch.termContext', 'switch.termContextText'],
    ['switch.termRule', 'switch.termRuleText'],
    ['switch.termCondition', 'switch.termConditionText'],
    ['switch.termAction', 'switch.termActionText'],
    ['switch.termBridge', 'switch.termBridgeText'],
    ['switch.termTransfer', 'switch.termTransferText'],
    ['switch.termUserDial', 'switch.termUserDialText'],
    ['switch.termGatewayDial', 'switch.termGatewayDialText'],
    ['switch.termDID', 'switch.termDIDText'],
    ['switch.termQueue', 'switch.termQueueText'],
    ['switch.termLua', 'switch.termLuaText'],
    ['switch.termNAT', 'switch.termNATText'],
    ['switch.termCapture', 'switch.termCaptureText'],
    ['switch.termSchedule', 'switch.termScheduleText'],
  ]

  return (
    <div className="max-w-4xl space-y-6">
      <section>
        <h3 className="text-sm font-medium">{t('switch.guideContextTitle')}</h3>
        <p className="mt-1 text-sm text-muted-foreground">{t('switch.guideContextBody')}</p>
        <table className="mt-3 w-full border-collapse text-sm">
          <thead>
            <tr className="border-b text-left text-xs uppercase tracking-wide text-muted-foreground">
              <th className="py-2 pr-4">{t('switch.guideSource')}</th>
              <th className="py-2">{t('switch.guideStartingContext')}</th>
            </tr>
          </thead>
          <tbody>
            <tr className="border-b">
              <td className="py-2 pr-4">{t('switch.guideInternal')}</td>
              <td className="py-2 font-mono">aicc</td>
            </tr>
            <tr className="border-b">
              <td className="py-2 pr-4">{t('switch.guideExternal')}</td>
              <td className="py-2 font-mono">public</td>
            </tr>
            <tr>
              <td className="py-2 pr-4">{t('switch.guideTransfer')}</td>
              <td className="py-2">{t('switch.guideTransferContext')}</td>
            </tr>
          </tbody>
        </table>
        <p className="mt-2 text-xs text-muted-foreground">{t('switch.guideContextNote')}</p>
      </section>

      <section>
        <h3 className="text-sm font-medium">{t('switch.guideTermsTitle')}</h3>
        <dl className="mt-2 divide-y rounded-md border">
          {terms.map(([term, text]) => (
            <div key={term} className="grid gap-1 px-3 py-2 sm:grid-cols-[180px_1fr]">
              <dt className="font-mono text-xs font-medium">{t(term)}</dt>
              <dd className="text-sm text-muted-foreground">{t(text)}</dd>
            </div>
          ))}
        </dl>
      </section>
    </div>
  )
}
