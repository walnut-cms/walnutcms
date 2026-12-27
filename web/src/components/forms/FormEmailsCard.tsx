import { Eye, PaperPlaneTilt, WarningCircle } from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card';
import { Field, fieldDescribedBy } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Notice } from '@/components/ui/notice';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { SwitchField } from '@/components/ui/switch-field';
import { useAuth } from '@/contexts/AuthContext';
import {
  useFormEmailOptions,
  usePreviewFormEmail,
  useTestFormEmail,
} from '@/hooks/useForms';
import { useCanManagePlugins } from '@/hooks/usePlugins';
import {
  type FormEmail,
  type FormEmailDraft,
  type FormEmailNotify,
  type FormEmailReply,
  hasPermission,
} from '@/lib/api';
import { errorMessage } from '@/lib/utils';
import { EmailBodyEditor } from './EmailBodyEditor';
import { EmailPreviewDialog } from './EmailPreviewDialog';
import type { FormEmailErrors } from './formEmail';
import { RecipientsField } from './RecipientsField';
import { SubjectInput } from './SubjectInput';

const showError = (error: Error) => toast.error(errorMessage(error));

/** What a form emails when someone submits it: the team, and the visitor. */
export function FormEmailsCard({
  siteId,
  draft,
  errors,
  problem,
  onChange,
}: {
  siteId: string;
  /** The form as it is on screen, saved or not. */
  draft: Omit<FormEmailDraft, 'kind'>;
  errors: FormEmailErrors;
  /** Why the form's fields cannot be used yet, for a preview or a test. */
  problem: string | null;
  onChange: (email: FormEmail) => void;
}) {
  const { t } = useTranslation('forms');
  const { user } = useAuth();
  const canManagePlugins = useCanManagePlugins();
  const { data: options, isError } = useFormEmailOptions(siteId);
  const preview = usePreviewFormEmail(siteId);
  const test = useTestFormEmail(siteId);

  const { email } = draft;
  const { notify, reply } = email;
  const { fields } = draft.schema;
  const emailFields = fields.filter(
    (field) => field.key && field.type === 'email',
  );
  const sender = options?.sender;

  const setNotify = (patch: Partial<FormEmailNotify>) =>
    onChange({ ...email, notify: { ...notify, ...patch } });
  const setReply = (patch: Partial<FormEmailReply>) =>
    onChange({ ...email, reply: { ...reply, ...patch } });

  const run = (action: () => void) =>
    problem ? toast.error(problem) : action();
  const sendTest = (kind: FormEmailDraft['kind']) =>
    run(() =>
      test.mutate(
        { ...draft, kind },
        {
          onSuccess: ({ sent_to }) =>
            toast.success(t('emails.testSent', { address: sent_to })),
          onError: showError,
        },
      ),
    );
  const testButton = (kind: FormEmailDraft['kind']) => (
    <Button
      variant="outline"
      size="sm"
      onClick={() => sendTest(kind)}
      disabled={test.isPending || !sender?.available}
    >
      <PaperPlaneTilt />
      {t('emails.sendTest')}
    </Button>
  );

  return (
    <Card>
      <CardHeader>
        <CardTitle role="heading" aria-level={2}>
          {t('emails.title')}
        </CardTitle>
        <CardDescription>
          {sender?.available
            ? t('emails.sentFrom', { address: sender.from_email })
            : t('emails.description')}
          {sender?.available && hasPermission(user, 'sites:manage') && (
            <>
              {' '}
              <Link
                to={`/sites/${siteId}/email`}
                className="font-medium text-violet underline-offset-4 hover:underline"
              >
                {t('emails.changeSender')}
              </Link>
            </>
          )}
        </CardDescription>
      </CardHeader>
      <CardContent className="divide-y divide-border p-0 sm:p-0">
        {isError && (
          <div className="px-5 py-5 sm:px-6">
            <Notice tone="danger">
              <WarningCircle />
              {t('emails.loadFailed')}
            </Notice>
          </div>
        )}
        {sender && !sender.available && (
          <div className="px-5 py-5 sm:px-6">
            <Notice tone="warning">
              <WarningCircle />
              <p>
                {canManagePlugins ? (
                  <>
                    {t('emails.off')}{' '}
                    <Link
                      to="/plugins"
                      className="font-medium underline underline-offset-4"
                    >
                      {t('emails.turnOn')}
                    </Link>
                  </>
                ) : (
                  t('emails.offAskAdmin')
                )}
              </p>
            </Notice>
          </div>
        )}

        <section className="space-y-5 px-5 py-5 sm:px-6">
          <SwitchField
            id="notify-enabled"
            label={t('emails.notify.label')}
            hint={t('emails.notify.hint')}
            checked={notify.enabled}
            onCheckedChange={(enabled) => setNotify({ enabled })}
          />
          {notify.enabled && (
            <>
              <RecipientsField
                id="notify-recipients"
                notify={notify}
                options={options}
                error={errors.to}
                onChange={setNotify}
              />
              <Field
                id="notify-subject"
                label={t('emails.subject')}
                error={errors.notifySubject}
              >
                <SubjectInput
                  id="notify-subject"
                  value={notify.subject}
                  onChange={(subject) => setNotify({ subject })}
                  fields={fields}
                  placeholder={t('emails.notify.subjectPlaceholder', {
                    form: draft.name || t('editor.untitled'),
                  })}
                  invalid={Boolean(errors.notifySubject)}
                  describedBy={fieldDescribedBy(
                    'notify-subject',
                    false,
                    errors.notifySubject,
                  )}
                />
              </Field>
              <SwitchField
                id="notify-answers"
                label={t('emails.notify.answers')}
                hint={t('emails.notify.answersHint')}
                checked={notify.include_answers}
                onCheckedChange={(include_answers) =>
                  setNotify({ include_answers })
                }
              />
              {testButton('notify')}
            </>
          )}
        </section>

        <section className="space-y-5 px-5 py-5 sm:px-6">
          <SwitchField
            id="reply-enabled"
            label={t('emails.reply.label')}
            hint={
              emailFields.length > 0 || reply.enabled
                ? t('emails.reply.hint')
                : t('emails.reply.needsField')
            }
            checked={reply.enabled}
            disabled={!reply.enabled && emailFields.length === 0}
            onCheckedChange={(enabled) =>
              setReply({
                enabled,
                field: emailFields.some(({ key }) => key === reply.field)
                  ? reply.field
                  : (emailFields[0]?.key ?? ''),
              })
            }
          />
          {reply.enabled && (
            <>
              <div className="grid gap-5 sm:grid-cols-2">
                <Field
                  id="reply-field"
                  label={t('emails.reply.field')}
                  error={errors.replyField}
                >
                  <Select
                    value={reply.field}
                    onValueChange={(field) => setReply({ field })}
                  >
                    <SelectTrigger
                      id="reply-field"
                      className="w-full"
                      aria-invalid={errors.replyField ? true : undefined}
                      aria-describedby={fieldDescribedBy(
                        'reply-field',
                        false,
                        errors.replyField,
                      )}
                    >
                      <SelectValue placeholder={t('emails.reply.pickField')} />
                    </SelectTrigger>
                    <SelectContent>
                      {emailFields.map(({ key, label }) => (
                        <SelectItem key={key} value={key}>
                          {label || key}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </Field>
                <Field
                  id="reply-to"
                  label={t('emails.reply.replyTo')}
                  error={errors.replyTo}
                >
                  <Input
                    id="reply-to"
                    type="email"
                    value={reply.reply_to}
                    onChange={(event) =>
                      setReply({ reply_to: event.target.value })
                    }
                    placeholder="team@example.com"
                    aria-invalid={errors.replyTo ? true : undefined}
                    aria-describedby={fieldDescribedBy(
                      'reply-to',
                      false,
                      errors.replyTo,
                    )}
                  />
                </Field>
              </div>
              <Field
                id="reply-subject"
                label={t('emails.subject')}
                error={errors.replySubject}
              >
                <SubjectInput
                  id="reply-subject"
                  value={reply.subject}
                  onChange={(subject) => setReply({ subject })}
                  fields={fields}
                  placeholder={t('emails.reply.subjectPlaceholder')}
                  invalid={Boolean(errors.replySubject)}
                  describedBy={fieldDescribedBy(
                    'reply-subject',
                    false,
                    errors.replySubject,
                  )}
                />
              </Field>
              <Field
                id="reply-body"
                label={t('emails.message')}
                error={errors.replyBody}
              >
                <EmailBodyEditor
                  id="reply-body"
                  label={t('emails.message')}
                  value={reply.body}
                  onChange={(body) => setReply({ body })}
                  fields={fields}
                  placeholder={t('emails.reply.messagePlaceholder')}
                  invalid={Boolean(errors.replyBody)}
                  describedBy={fieldDescribedBy(
                    'reply-body',
                    false,
                    errors.replyBody,
                  )}
                />
              </Field>
              <div className="flex flex-wrap gap-2">
                <Button
                  variant="outline"
                  size="sm"
                  disabled={preview.isPending}
                  onClick={() =>
                    run(() =>
                      preview.mutate(
                        { ...draft, kind: 'reply' },
                        { onError: showError },
                      ),
                    )
                  }
                >
                  <Eye />
                  {t('emails.preview')}
                </Button>
                {testButton('reply')}
              </div>
            </>
          )}
        </section>
      </CardContent>
      <EmailPreviewDialog email={preview.data} onClose={preview.reset} />
    </Card>
  );
}
