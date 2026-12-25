import { docs } from './site';

/** The questions on the home page and in llms.txt. */
export const questions: {
  question: string;
  answer: string;
  links?: { label: string; href: string }[];
}[] = [
  {
    question: 'Is WalnutCMS open source?',
    answer: 'Yes. WalnutCMS is released under the MIT license. You can run and modify it on your own infrastructure.',
  },
  {
    question: 'Is it ready for production?',
    answer: 'WalnutCMS is in beta. The documentation describes what works today, and the roadmap lists what is still planned.',
    links: [{ label: 'Roadmap', href: docs('guides/roadmap') }],
  },
  {
    question: 'What do I need to host it?',
    answer: 'A Linux server (amd64 or arm64) and PostgreSQL 14 or newer. The Go binary includes the admin dashboard, and files can be stored in Cloudflare R2, S3-compatible storage, or a local directory.',
    links: [{ label: 'Self-hosting guide', href: docs('self-hosting') }],
  },
  {
    question: 'Can I give editors access to specific sites?',
    answer: 'Yes. Assign people to individual sites and use built-in or custom roles to control what they can view, edit, or publish.',
    links: [{ label: 'Users and roles', href: docs('guides/users-and-roles') }],
  },
  {
    question: 'Can a site publish in multiple languages?',
    answer: 'Yes. Link translations of an entry and set fallback languages for each site. You can also translate taxonomy terms, media alt text and captions, and form labels.',
    links: [{ label: 'Localization guide', href: docs('guides/localization') }],
  },
  {
    question: 'Can I bring content from WordPress or Ghost?',
    answer: 'Yes. Install the WordPress or Ghost importer sidecar plugin to bring in a WordPress WXR export, a Ghost JSON export, or a Ghost backup ZIP.',
    links: [
      { label: 'WordPress importer', href: docs('guides/wordpress') },
      { label: 'Ghost importer', href: docs('guides/ghost') },
    ],
  },
];
