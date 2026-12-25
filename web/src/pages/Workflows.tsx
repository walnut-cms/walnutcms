import {
  ArrowRight,
  FloppyDisk,
  PencilSimple,
  Plus,
  Trash,
} from '@phosphor-icons/react';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import {
  Page,
  PageActions,
  PageDescription,
  PageHeader,
  PageHeading,
  PageTitle,
} from '@/components/ui/page';
import { RowAction, RowActions } from '@/components/ui/row-action';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { Skeleton } from '@/components/ui/skeleton';
import { Switch } from '@/components/ui/switch';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { removeOnSaveNote, useConfirmDelete } from '@/hooks/useConfirmDelete';
import { useSiteStore } from '@/hooks/useSites';
import { useUpdateWorkflows, useWorkflows } from '@/hooks/useWorkflows';
import type {
  WorkflowDefinition,
  WorkflowStage,
  WorkflowTransition,
} from '@/lib/api';
import { roleLabel, USER_ROLES } from '@/lib/constants';
import {
  contentStagePresentation,
  isBuiltInContentStage,
} from '@/lib/contentStatus';
import { cn, errorMessage } from '@/lib/utils';

const roleOptions = Object.keys(USER_ROLES);

function StageKeyChip({ stageKey }: { stageKey: string }) {
  const { t } = useTranslation('workflows');
  const presentation = contentStagePresentation(stageKey);

  return (
    <span className="inline-flex items-center gap-2 whitespace-nowrap rounded-md border border-border bg-muted/50 px-2 py-1 text-xs text-foreground">
      <span className={cn('size-1.5 rounded-full', presentation.dotClass)} />
      {stageKey || t('anyStage')}
    </span>
  );
}

const emptyStage = (position: number): WorkflowStage => ({
  key: '',
  name: '',
  position,
  color: '#e2e8f0',
  is_initial: position === 0,
  is_final: false,
});

const SCHEDULED_STAGE_KEY = 'scheduled';

const emptyTransition = (): WorkflowTransition => ({
  key: '',
  name: '',
  from_stage_key: '',
  to_stage_key: '',
  allowed_roles: ['editor', 'admin', 'super_admin'],
  requires_schedule: false,
});

function StageDot({ stage }: { stage: WorkflowDefinition['stages'][number] }) {
  return (
    <span
      aria-hidden
      className={cn(
        'size-2 rounded-full',
        contentStagePresentation(stage.key).dotClass,
      )}
      style={
        isBuiltInContentStage(stage.key) || !stage.color
          ? undefined
          : { backgroundColor: stage.color }
      }
    />
  );
}

function cloneWorkflow(workflow: WorkflowDefinition): WorkflowDefinition {
  return {
    ...workflow,
    stages: workflow.stages.map((stage) => ({ ...stage })),
    transitions: workflow.transitions.map((transition) => ({
      ...transition,
      allowed_roles: [...transition.allowed_roles],
    })),
  };
}

/** Replaces the item at `index`, or appends when `index` is null. */
function upsertAt<T>(items: T[], index: number | null, item: T): T[] {
  return index === null
    ? [...items, item]
    : items.map((current, i) => (i === index ? item : current));
}

/** Dialog state for adding (index null) or editing one list item. The draft
 * outlives `open` so the dialog keeps its content while it animates out. */
function useItemEditor<T>() {
  const [open, setOpen] = useState(false);
  const [index, setIndex] = useState<number | null>(null);
  const [draft, setDraft] = useState<T | null>(null);
  const start = (nextDraft: T, nextIndex: number | null = null) => {
    setIndex(nextIndex);
    setDraft(nextDraft);
    setOpen(true);
  };
  return { open, setOpen, index, draft, setDraft, start };
}

export function Workflows() {
  const { t } = useTranslation(['workflows', 'common']);
  const siteId = useSiteStore();
  const { confirmDelete, dialog: confirmDeleteDialog } = useConfirmDelete();
  const { data: workflows = [], isLoading } = useWorkflows(siteId);
  const updateWorkflows = useUpdateWorkflows();

  const [selectedWorkflowKey, setSelectedWorkflowKey] = useState('');
  const [draftWorkflow, setDraftWorkflow] = useState<WorkflowDefinition | null>(
    null,
  );

  const stageEditor = useItemEditor<WorkflowStage>();
  const {
    open: stageDialogOpen,
    setOpen: setStageDialogOpen,
    index: editingStageIndex,
    draft: draftStage,
    setDraft: setDraftStage,
  } = stageEditor;

  const transitionEditor = useItemEditor<WorkflowTransition>();
  const {
    open: transitionDialogOpen,
    setOpen: setTransitionDialogOpen,
    index: editingTransitionIndex,
    draft: draftTransition,
    setDraft: setDraftTransition,
  } = transitionEditor;

  useEffect(() => {
    if (workflows.length === 0) {
      setDraftWorkflow(null);
      return;
    }
    const nextSelectedKey = selectedWorkflowKey || workflows[0].key;
    setSelectedWorkflowKey(nextSelectedKey);
    const workflow =
      workflows.find((item) => item.key === nextSelectedKey) || workflows[0];
    if (draftWorkflow?.key !== workflow.key) {
      setDraftWorkflow(cloneWorkflow(workflow));
    }
  }, [draftWorkflow?.key, selectedWorkflowKey, workflows]);

  const handleSave = async () => {
    if (!draftWorkflow) return;
    try {
      const nextWorkflows = workflows.map((workflow) =>
        workflow.key === draftWorkflow.key ? draftWorkflow : workflow,
      );
      await updateWorkflows.mutateAsync({ siteId, workflows: nextWorkflows });
      toast.success(t('saved'));
    } catch (error) {
      toast.error(errorMessage(error, t('saveFailed')));
    }
  };

  const updateDraftList = <K extends 'stages' | 'transitions'>(
    key: K,
    update: (items: WorkflowDefinition[K]) => WorkflowDefinition[K],
  ) =>
    setDraftWorkflow((current) =>
      current ? { ...current, [key]: update(current[key]) } : current,
    );

  const openNewStage = () =>
    stageEditor.start(emptyStage(draftWorkflow?.stages.length || 0));
  const openEditStage = (index: number) => {
    if (draftWorkflow)
      stageEditor.start({ ...draftWorkflow.stages[index] }, index);
  };
  const saveStage = () => {
    if (!draftStage) return;
    updateDraftList('stages', (stages) =>
      upsertAt(stages, editingStageIndex, draftStage),
    );
    setStageDialogOpen(false);
  };
  const removeStage = (index: number) =>
    updateDraftList('stages', (stages) => stages.filter((_, i) => i !== index));

  const openNewTransition = () => transitionEditor.start(emptyTransition());
  const openEditTransition = (index: number) => {
    if (draftWorkflow) {
      transitionEditor.start({ ...draftWorkflow.transitions[index] }, index);
    }
  };
  const saveTransition = () => {
    if (!draftTransition) return;
    updateDraftList('transitions', (transitions) =>
      upsertAt(transitions, editingTransitionIndex, draftTransition),
    );
    setTransitionDialogOpen(false);
  };
  const removeTransition = (index: number) =>
    updateDraftList('transitions', (transitions) =>
      transitions.filter((_, i) => i !== index),
    );

  return (
    <Page>
      <PageHeader>
        <PageHeading>
          <PageTitle>{t('title')}</PageTitle>
          <PageDescription>{t('description')}</PageDescription>
        </PageHeading>
        <PageActions>
          <Button
            onClick={handleSave}
            disabled={!draftWorkflow || updateWorkflows.isPending}
          >
            <FloppyDisk className="h-4 w-4" />
            {t('saveChanges')}
          </Button>
        </PageActions>
      </PageHeader>

      <Card>
        <CardContent className="p-0 sm:p-0">
          {isLoading ? (
            <div className="space-y-2 p-5 sm:p-6">
              {Array.from({ length: 2 }).map((_, index) => (
                <Skeleton key={index} className="h-16 w-full rounded-2xl" />
              ))}
            </div>
          ) : workflows.length > 0 ? (
            <div className="flex flex-wrap divide-x divide-border/60">
              {workflows.map((workflow) => {
                const isSelected = draftWorkflow?.key === workflow.key;
                return (
                  <button
                    key={workflow.key}
                    type="button"
                    onClick={() => {
                      if (isSelected) return;
                      setSelectedWorkflowKey(workflow.key);
                      setDraftWorkflow(cloneWorkflow(workflow));
                    }}
                    className={`flex-1 flex flex-col items-start px-6 py-4 text-left transition-colors focus-visible:outline-none focus-visible:bg-muted/40 ${
                      isSelected
                        ? 'bg-muted/60 hover:bg-muted/70'
                        : 'bg-card hover:bg-muted/30'
                    }`}
                  >
                    <div className="flex items-center gap-2 mb-1 w-full">
                      <span
                        className={`h-1.5 w-1.5 rounded-full shrink-0 transition-colors ${
                          isSelected ? 'bg-foreground' : 'bg-transparent'
                        }`}
                      />
                      <span className="font-medium text-foreground">
                        {isSelected ? draftWorkflow.name : workflow.name}
                      </span>
                      {workflow.is_system && (
                        <Badge className="ml-auto">{t('system')}</Badge>
                      )}
                    </div>
                    <span className="text-xs text-muted-foreground">
                      {isSelected && draftWorkflow.stages.length > 0 ? (
                        <span className="flex flex-wrap gap-x-4 gap-y-2 pt-1">
                          {draftWorkflow.stages.map((stage, index) => (
                            <span
                              key={stage.key || index}
                              className="inline-flex items-center gap-1.5"
                            >
                              <StageDot stage={stage} />
                              {stage.name}
                            </span>
                          ))}
                        </span>
                      ) : (
                        t('stageCount', { count: workflow.stages?.length ?? 0 })
                      )}
                    </span>
                  </button>
                );
              })}
            </div>
          ) : (
            <div className="py-12 text-center">
              <p className="text-sm text-muted-foreground">{t('empty')}</p>
            </div>
          )}
        </CardContent>
      </Card>

      {!draftWorkflow ? (
        <div className="rounded-2xl border border-dashed py-16 text-center bg-muted/10">
          <p className="text-sm font-medium text-muted-foreground">
            {t('selectPrompt')}
          </p>
        </div>
      ) : (
        <div className="space-y-8">
          <Card>
            <CardHeader>
              <CardTitle>{t('general.title')}</CardTitle>
              <CardDescription>{t('general.description')}</CardDescription>
            </CardHeader>
            <CardContent className="space-y-6">
              <div className="grid max-w-4xl gap-6 lg:grid-cols-2">
                <div className="space-y-2">
                  <Label>{t('fields.name')}</Label>
                  <Input
                    value={draftWorkflow.name}
                    onChange={(event) =>
                      setDraftWorkflow((curr) =>
                        curr ? { ...curr, name: event.target.value } : curr,
                      )
                    }
                  />
                </div>
                <div className="space-y-2">
                  <Label>{t('fields.key')}</Label>
                  <Input value={draftWorkflow.key} disabled />
                </div>
              </div>
              <div className="max-w-4xl space-y-2">
                <Label>{t('fields.description')}</Label>
                <Textarea
                  value={draftWorkflow.description || ''}
                  className="resize-none"
                  onChange={(event) =>
                    setDraftWorkflow((curr) =>
                      curr
                        ? { ...curr, description: event.target.value }
                        : curr,
                    )
                  }
                  rows={2}
                />
              </div>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <div>
                <CardTitle>{t('stages.title')}</CardTitle>
                <CardDescription>{t('stages.description')}</CardDescription>
              </div>
              <CardAction>
                <Button onClick={openNewStage} size="sm" variant="outline">
                  <Plus className="h-4 w-4" /> {t('stages.add')}
                </Button>
              </CardAction>
            </CardHeader>
            <CardContent className="p-0 sm:p-0">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-[200px]">
                      {t('fields.name')}
                    </TableHead>
                    <TableHead>{t('fields.key')}</TableHead>
                    <TableHead>{t('stages.properties')}</TableHead>
                    <TableHead className="text-right">
                      {t('common:table.actions')}
                    </TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {draftWorkflow.stages.length === 0 ? (
                    <TableRow>
                      <TableCell
                        colSpan={4}
                        className="h-24 text-center text-muted-foreground"
                      >
                        {t('stages.empty')}
                      </TableCell>
                    </TableRow>
                  ) : (
                    draftWorkflow.stages.map((stage, i) => (
                      <TableRow key={stage.key}>
                        <TableCell className="font-medium">
                          <div className="flex items-center gap-2.5">
                            <StageDot stage={stage} />
                            {stage.name}
                          </div>
                        </TableCell>
                        {/* The name already carries the stage dot, so the key
                            is plain text here. */}
                        <TableCell className="text-xs text-muted-foreground">
                          {stage.key}
                        </TableCell>
                        <TableCell>
                          <div className="flex gap-2">
                            {stage.is_initial && (
                              <Badge>{t('stages.initial')}</Badge>
                            )}
                            {stage.is_final && (
                              <Badge>{t('stages.final')}</Badge>
                            )}
                          </div>
                        </TableCell>
                        <TableCell>
                          <RowActions>
                            <RowAction
                              label={t('editLabel', { name: stage.name })}
                              onClick={() => openEditStage(i)}
                            >
                              <PencilSimple />
                            </RowAction>
                            <RowAction
                              label={t('deleteLabel', { name: stage.name })}
                              destructive
                              onClick={async () => {
                                const confirmed = await confirmDelete({
                                  title: t('stages.deleteTitle', {
                                    name: stage.name,
                                  }),
                                  description: removeOnSaveNote(),
                                });
                                if (confirmed) removeStage(i);
                              }}
                            >
                              <Trash />
                            </RowAction>
                          </RowActions>
                        </TableCell>
                      </TableRow>
                    ))
                  )}
                </TableBody>
              </Table>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <div>
                <CardTitle>{t('transitions.title')}</CardTitle>
                <CardDescription>
                  {t('transitions.description')}
                </CardDescription>
              </div>
              <CardAction>
                <Button onClick={openNewTransition} size="sm" variant="outline">
                  <Plus className="h-4 w-4" /> {t('transitions.add')}
                </Button>
              </CardAction>
            </CardHeader>
            <CardContent className="p-0 sm:p-0">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-[180px]">
                      {t('transitions.action')}
                    </TableHead>
                    <TableHead>{t('transitions.path')}</TableHead>
                    <TableHead>{t('transitions.roles')}</TableHead>
                    <TableHead className="text-right">
                      {t('common:table.actions')}
                    </TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {draftWorkflow.transitions.length === 0 ? (
                    <TableRow>
                      <TableCell
                        colSpan={4}
                        className="h-24 text-center text-muted-foreground"
                      >
                        {t('transitions.empty')}
                      </TableCell>
                    </TableRow>
                  ) : (
                    draftWorkflow.transitions.map((transition, i) => {
                      return (
                        <TableRow key={transition.key}>
                          <TableCell className="font-medium">
                            {transition.name}
                          </TableCell>
                          <TableCell>
                            <div className="flex items-center gap-2 text-sm">
                              <StageKeyChip
                                stageKey={transition.from_stage_key}
                              />
                              <ArrowRight className="h-3.5 w-3.5 text-muted-foreground" />
                              <StageKeyChip
                                stageKey={transition.to_stage_key}
                              />
                            </div>
                          </TableCell>
                          <TableCell>
                            <div className="flex flex-wrap gap-1">
                              {transition.allowed_roles
                                .slice(0, 3)
                                .map((role) => (
                                  <Badge key={role}>{roleLabel(role)}</Badge>
                                ))}
                              {transition.allowed_roles.length > 3 && (
                                <Badge>
                                  +{transition.allowed_roles.length - 3}
                                </Badge>
                              )}
                            </div>
                          </TableCell>
                          <TableCell>
                            <RowActions>
                              <RowAction
                                label={t('editLabel', {
                                  name: transition.name,
                                })}
                                onClick={() => openEditTransition(i)}
                              >
                                <PencilSimple />
                              </RowAction>
                              <RowAction
                                label={t('deleteLabel', {
                                  name: transition.name,
                                })}
                                destructive
                                onClick={async () => {
                                  const confirmed = await confirmDelete({
                                    title: t('transitions.deleteTitle', {
                                      name: transition.name,
                                    }),
                                    description: removeOnSaveNote(),
                                  });
                                  if (confirmed) removeTransition(i);
                                }}
                              >
                                <Trash />
                              </RowAction>
                            </RowActions>
                          </TableCell>
                        </TableRow>
                      );
                    })
                  )}
                </TableBody>
              </Table>
            </CardContent>
          </Card>
        </div>
      )}

      <Dialog open={stageDialogOpen} onOpenChange={setStageDialogOpen}>
        <DialogContent className="sm:max-w-[500px]">
          <DialogHeader>
            <DialogTitle>
              {editingStageIndex !== null
                ? t('stages.editTitle')
                : t('stages.newTitle')}
            </DialogTitle>
          </DialogHeader>
          {draftStage && (
            <div className="grid gap-5 py-4">
              <div className="space-y-2">
                <Label>{t('stages.name')}</Label>
                <Input
                  value={draftStage.name}
                  onChange={(e) =>
                    setDraftStage({ ...draftStage, name: e.target.value })
                  }
                  placeholder={t('stages.namePlaceholder')}
                />
              </div>
              <div className="grid grid-cols-2 gap-4">
                <div className="space-y-2">
                  <Label>{t('stages.key')}</Label>
                  <Input
                    value={draftStage.key}
                    onChange={(e) =>
                      setDraftStage({ ...draftStage, key: e.target.value })
                    }
                    placeholder="in_review"
                  />
                </div>
                <div className="space-y-2">
                  <Label>{t('stages.color')}</Label>
                  <div className="flex gap-2 items-center">
                    <div
                      className="size-9 rounded-sm border shrink-0"
                      style={{ backgroundColor: draftStage.color || '#ccc' }}
                    />
                    <Input
                      value={draftStage.color || ''}
                      onChange={(e) =>
                        setDraftStage({ ...draftStage, color: e.target.value })
                      }
                      placeholder="#HEX"
                    />
                  </div>
                </div>
              </div>
              <div className="flex items-center justify-between border-t border-b py-3 mt-2">
                <div className="flex items-center gap-2">
                  <Switch
                    checked={draftStage.is_initial}
                    onCheckedChange={(c) =>
                      setDraftStage({ ...draftStage, is_initial: c })
                    }
                  />
                  <Label className="cursor-pointer">
                    {t('stages.initialState')}
                  </Label>
                </div>
                <div className="flex items-center gap-2">
                  <Switch
                    checked={draftStage.is_final}
                    onCheckedChange={(c) =>
                      setDraftStage({ ...draftStage, is_final: c })
                    }
                  />
                  <Label className="cursor-pointer">
                    {t('stages.finalState')}
                  </Label>
                </div>
              </div>
            </div>
          )}
          <DialogFooter>
            <Button variant="outline" onClick={() => setStageDialogOpen(false)}>
              {t('common:actions.cancel')}
            </Button>
            <Button onClick={saveStage}>{t('stages.save')}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={transitionDialogOpen}
        onOpenChange={setTransitionDialogOpen}
      >
        <DialogContent className="sm:max-w-[600px]">
          <DialogHeader>
            <DialogTitle>
              {editingTransitionIndex !== null
                ? t('transitions.editTitle')
                : t('transitions.newTitle')}
            </DialogTitle>
          </DialogHeader>
          {draftTransition && (
            <div className="grid gap-5 py-4">
              <div className="grid grid-cols-2 gap-4">
                <div className="space-y-2">
                  <Label>{t('transitions.name')}</Label>
                  <Input
                    value={draftTransition.name}
                    onChange={(e) =>
                      setDraftTransition({
                        ...draftTransition,
                        name: e.target.value,
                      })
                    }
                    placeholder={t('transitions.namePlaceholder')}
                  />
                </div>
                <div className="space-y-2">
                  <Label>{t('transitions.key')}</Label>
                  <Input
                    value={draftTransition.key}
                    onChange={(e) =>
                      setDraftTransition({
                        ...draftTransition,
                        key: e.target.value,
                      })
                    }
                    placeholder="publish_action"
                  />
                </div>
              </div>

              <div className="grid grid-cols-[1fr_auto_1fr] items-center gap-3">
                <div className="space-y-2">
                  <Label>{t('transitions.from')}</Label>
                  <Select
                    value={draftTransition.from_stage_key}
                    onValueChange={(v) =>
                      setDraftTransition({
                        ...draftTransition,
                        from_stage_key: v,
                      })
                    }
                  >
                    <SelectTrigger>
                      <SelectValue placeholder={t('anyStage')} />
                    </SelectTrigger>
                    <SelectContent>
                      {draftWorkflow?.stages.map((s) => (
                        <SelectItem key={s.key} value={s.key}>
                          {s.name || s.key}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
                <ArrowRight className="h-4 w-4 text-muted-foreground mt-6" />
                <div className="space-y-2">
                  <Label>{t('transitions.to')}</Label>
                  <Select
                    value={draftTransition.to_stage_key}
                    onValueChange={(v) =>
                      setDraftTransition({
                        ...draftTransition,
                        to_stage_key: v,
                        // Entries only publish from scheduled with a publish
                        // time, so moving there always asks for one.
                        requires_schedule: v === SCHEDULED_STAGE_KEY,
                      })
                    }
                  >
                    <SelectTrigger>
                      <SelectValue
                        placeholder={t('transitions.toPlaceholder')}
                      />
                    </SelectTrigger>
                    <SelectContent>
                      {draftWorkflow?.stages.map((s) => (
                        <SelectItem key={s.key} value={s.key}>
                          {s.name || s.key}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              </div>

              <div className="space-y-3 pt-2">
                <Label>{t('transitions.roles')}</Label>
                <div className="flex flex-wrap gap-2">
                  {roleOptions.map((role) => {
                    const enabled =
                      draftTransition.allowed_roles.includes(role);
                    return (
                      <button
                        key={role}
                        type="button"
                        onClick={() => {
                          let roles = [...draftTransition.allowed_roles];
                          if (enabled) roles = roles.filter((r) => r !== role);
                          else roles.push(role);
                          setDraftTransition({
                            ...draftTransition,
                            allowed_roles: roles,
                          });
                        }}
                        className={cn(
                          'rounded-full border px-3 py-1 text-xs font-medium transition-[background-color,border-color,color]',
                          enabled
                            ? 'border-primary bg-primary text-primary-foreground'
                            : 'border-border bg-background text-muted-foreground hover:bg-muted',
                        )}
                      >
                        {roleLabel(role)}
                      </button>
                    );
                  })}
                </div>
              </div>
            </div>
          )}
          <DialogFooter>
            <Button
              variant="outline"
              onClick={() => setTransitionDialogOpen(false)}
            >
              {t('common:actions.cancel')}
            </Button>
            <Button onClick={saveTransition}>{t('transitions.save')}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      {confirmDeleteDialog}
    </Page>
  );
}
