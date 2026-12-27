// Fictional demo data. Every name, address, and domain is invented. The two sites
// belong to one company that makes trail maps, and are named for what they do.

export const sites = [
  {
    id: 'marketing',
    name: 'Marketing',
    domain: 'www.company.example',
    description: 'The public website, with walking stories, events, and the newsletter.',
    bucket: 'marketing-media',
  },
  {
    id: 'docs',
    name: 'Docs',
    domain: 'docs.company.example',
    description: 'Help articles and release notes for the trail maps app.',
    bucket: 'docs-media',
  },
];

export const staff = [
  { key: 'editor', name: 'Tomas Lindqvist', email: 'tomas.lindqvist@example.com', role: 'editor' },
  { key: 'author', name: 'Priya Raman', email: 'priya.raman@example.com', role: 'author' },
  { key: 'author2', name: 'Lena Fischer', email: 'lena.fischer@example.com', role: 'author' },
  { key: 'viewer', name: 'Owen Hart', email: 'owen.hart@example.com', role: 'viewer' },
  { key: 'admin', name: 'Sofia Marquez', email: 'sofia.marquez@example.com', role: 'admin' },
];

export const categories = ['Routes', 'Gear', 'Skills', 'Field reports'];
export const tags = ['Winter', 'Beginner', 'Multi-day', 'Navigation', 'Water', 'Huts'];

const paragraph = (text) => ({ type: 'paragraph', content: [{ type: 'text', text }] });
const heading = (level, text) => ({ type: 'heading', attrs: { level }, content: [{ type: 'text', text }] });
const bullets = (items) => ({
  type: 'bulletList',
  content: items.map((item) => ({ type: 'listItem', content: [paragraph(item)] })),
});

const featureBody = {
  type: 'doc',
  content: [
    paragraph('A ridge rarely looks the way the map suggests. Contour lines tell you where the ground rises, but they say little about loose rock, late snow, or the wind that arrives after lunch. The habit that keeps a walk enjoyable is reading the line from a distance, while turning back still costs nothing.'),
    heading(2, 'Start from the far side'),
    paragraph('Find a viewpoint across the valley before you commit. From there the steps, notches, and escape gullies appear in profile, and you can name the point at which the day stops being reversible.'),
    bullets([
      'Mark the last place you could descend comfortably.',
      'Note which sections face the prevailing wind.',
      'Agree on a turnaround time before you leave the valley.',
    ]),
    heading(2, 'Watch the afternoon build'),
    paragraph('Cloud that forms early and grows upward is the clearest warning you will get. Treat it as a schedule rather than a surprise, and plan to be below the crest before it matures.'),
    paragraph('None of this needs special equipment. It needs a few quiet minutes with a flask of coffee, looking at the mountain instead of the phone.'),
  ],
};

const body = (intro, section, detail) => ({
  type: 'doc',
  content: [paragraph(intro), heading(2, section), paragraph(detail)],
});

export const articles = [
  {
    key: 'ridge',
    title: 'Reading a ridge line before you commit',
    excerpt: 'How to judge a route from across the valley while turning back still costs nothing.',
    metaDescription: 'A practical way to read ridge lines, wind, and afternoon cloud before you start climbing.',
    document: featureBody,
    category: 'Skills',
    tags: ['Navigation', 'Beginner'],
    image: 0,
    author: 'author',
    stage: 'published',
    revisions: 3,
  },
  {
    key: 'kit',
    title: 'The lightweight kit for a three-day traverse',
    excerpt: 'Everything we carried across the high route, and the two things we would leave behind.',
    document: body('Three days is long enough to punish a heavy pack and short enough to forgive a missing luxury.', 'What stayed in the pack', 'A tarp, a quilt, and a single pot covered almost every night we spent on the traverse.'),
    category: 'Gear',
    tags: ['Multi-day'],
    image: 1,
    author: 'author2',
    stage: 'published',
    revisions: 1,
  },
  {
    key: 'winter',
    title: 'Winter routes that stay open through March',
    excerpt: 'Six lower-level walks that remain safe and rewarding when the high passes close.',
    document: body('Snow closes the passes long before it closes the valleys.', 'Six routes to keep in reserve', 'Each of these stays below the avalanche zone and has a bus connection at both ends.'),
    category: 'Routes',
    tags: ['Winter'],
    image: 2,
    author: 'editor',
    stage: 'published',
    revisions: 2,
  },
  {
    key: 'nav',
    title: 'Navigating without a phone',
    excerpt: 'A map, a compass, and an hour of practice on a familiar hill.',
    document: body('Batteries fail at the least convenient moment.', 'Practice somewhere familiar', 'Take a bearing to a landmark you can already see, then walk it and check your work.'),
    category: 'Skills',
    tags: ['Navigation', 'Beginner'],
    image: 3,
    author: 'author',
    stage: 'published',
    revisions: 1,
  },
  {
    key: 'crews',
    title: 'Why trail crews start before dawn',
    excerpt: 'A morning with the people who keep the high paths walkable.',
    document: body('By the time most walkers reach the trailhead, the crew has already moved a ton of stone.', 'The work nobody sees', 'Drainage is the whole job. A path that sheds water lasts decades; one that does not lasts a season.'),
    category: 'Field reports',
    tags: ['Multi-day'],
    image: 4,
    author: 'editor',
    stage: 'published',
    revisions: 1,
  },
  {
    key: 'shell',
    title: 'Repairing a torn rain shell in the field',
    excerpt: 'Tape, patience, and a dry evening in the hut.',
    document: body('A small tear becomes a large one in the first strong wind.', 'Clean, dry, round the corners', 'Rounded patch corners stop the tape from lifting, even after a week of rain.'),
    category: 'Gear',
    tags: ['Huts'],
    image: 5,
    author: 'author2',
    stage: 'published',
    revisions: 1,
  },
  {
    key: 'huts',
    title: 'Five huts worth the long approach',
    excerpt: 'Remote stays that repay a full day of walking.',
    document: body('The best huts are the ones you have to earn.', 'How we chose', 'Every hut on this list has running water, a warden in summer, and a view you will remember.'),
    category: 'Routes',
    tags: ['Huts', 'Multi-day'],
    image: 2,
    author: 'author',
    stage: 'scheduled',
    scheduledInDays: 3,
  },
  {
    key: 'melt',
    title: 'Spring melt: crossing rivers safely',
    excerpt: 'When to wade, when to wait, and when to walk the long way round.',
    document: body('The water you can cross at dawn may be impassable by mid-afternoon.', 'Read the banks', 'Fresh silt and flattened grass show how high the river reached yesterday.'),
    category: 'Skills',
    tags: ['Water'],
    image: 3,
    author: 'editor',
    stage: 'scheduled',
    scheduledInDays: 9,
  },
  {
    key: 'boots',
    title: 'How we test boots on wet granite',
    excerpt: 'Forty pairs, one slab, and a lot of careful falling.',
    document: body('Grip claims are easy to print and hard to verify.', 'The method', 'We use the same wet slab for every pair and record the angle at which each sole lets go.'),
    category: 'Gear',
    tags: ['Water'],
    image: 1,
    author: 'author2',
    stage: 'in_review',
  },
  {
    key: 'etiquette',
    title: 'Campsite etiquette for busy weekends',
    excerpt: 'A short list of habits that keep popular spots pleasant for everyone.',
    document: body('Popularity is not the problem. Carelessness is.', 'The short list', 'Arrive early, pitch small, keep noise down after dark, and leave the spot cleaner than you found it.'),
    category: 'Field reports',
    tags: ['Beginner'],
    image: 4,
    author: 'owner',
    stage: 'in_review',
  },
  {
    key: 'water',
    title: 'Packing water for dry-country walks',
    excerpt: 'Working out how much to carry when the map shows no streams.',
    metaDescription: 'A simple way to estimate how much water to carry on a dry-country walk.',
    document: {
      type: 'doc',
      content: [
        paragraph('Water is the heaviest thing you carry and the last thing you want to run out of. On a dry-country walk, the map may show a stream that has not flowed since spring, so the plan has to work without it.'),
        heading(2, 'A simple estimate'),
        paragraph('Start with half a litre per hour of walking, then adjust for heat and climbing. Add a litre for cooking and another for the morning if you are camping without a reliable source.'),
        bullets([
          'Check recent trip reports rather than last year’s guidebook.',
          'Note the last certain refill point on your map.',
          'Drink early. Carrying water you never drink helps nobody.',
        ]),
        heading(2, 'When a source is dry'),
        paragraph('Decide your turnaround rule before you leave. If a planned refill fails and you hold less than half of what the next section needs, walk back to the last certain water.'),
        paragraph('The extra weight feels unreasonable for the first hour and entirely sensible for the rest of the day.'),
      ],
    },
    category: 'Skills',
    tags: ['Water', 'Beginner'],
    image: 5,
    author: 'owner',
    stage: 'draft',
  },
  {
    key: 'summits',
    title: 'The case for slower summits',
    excerpt: 'What you notice when the top stops being the point.',
    document: body('Most mountain days are decided in the first hour.', 'Walk the first hour slowly', 'A pace that feels too easy at the start is usually the right one at the end.'),
    category: 'Routes',
    tags: ['Beginner'],
    author: 'owner',
    stage: 'draft',
  },
  {
    key: 'roundup',
    title: 'Gear roundup: last season’s favourites',
    excerpt: 'Retired from the front page after the new edition.',
    document: body('A look back at what earned its place.', 'The shortlist', 'Replaced by this year’s edition.'),
    category: 'Gear',
    tags: [],
    author: 'editor',
    stage: 'archived',
  },
];

export const eventType = {
  key: 'event',
  name: 'Event',
  description: 'Guided walks, talks, and workshops.',
  title_field: 'title',
  slug_field: 'title',
  is_public: true,
  workflow_key: 'editorial_default',
  schema: {
    fields: [
      { key: 'title', label: 'Title', type: 'text', required: true },
      { key: 'summary', label: 'Summary', type: 'textarea' },
      { key: 'starts_at', label: 'Starts at', type: 'datetime', required: true },
      { key: 'capacity', label: 'Capacity', type: 'number' },
      {
        key: 'difficulty',
        label: 'Difficulty',
        type: 'select',
        options: [
          { label: 'Easy', value: 'easy' },
          { label: 'Moderate', value: 'moderate' },
          { label: 'Strenuous', value: 'strenuous' },
        ],
      },
      { key: 'poster', label: 'Poster', type: 'media' },
      { key: 'related_article', label: 'Related article', type: 'reference', allowed_types: ['article'] },
      { key: 'booking_open', label: 'Booking open', type: 'boolean' },
    ],
  },
  taxonomies: [{ taxonomy_key: 'tags', is_required: false, is_multiple: true, position: 0 }],
};

export const events = [
  { title: 'Map and compass morning', summary: 'A beginner session on the lower slopes.', days: 12, capacity: 16, difficulty: 'easy' },
  { title: 'Autumn ridge walk', summary: 'A guided day on the northern crest.', days: 24, capacity: 10, difficulty: 'strenuous' },
  { title: 'Trail crew open day', summary: 'Meet the people who build the paths.', days: 40, capacity: 40, difficulty: 'moderate' },
];

export const releaseNoteType = {
  key: 'release_note',
  name: 'Release note',
  description: 'What changed in each version of the app.',
  title_field: 'title',
  slug_field: 'title',
  is_public: true,
  workflow_key: 'editorial_default',
  schema: {
    fields: [
      { key: 'title', label: 'Title', type: 'text', required: true },
      { key: 'details', label: 'Details', type: 'textarea' },
      { key: 'released_at', label: 'Released at', type: 'datetime' },
    ],
  },
};

export const releaseNotes = [
  { title: 'Version 4.1: faster map downloads', details: 'Offline maps download in the background and resume after a lost connection.' },
  { title: 'Version 4.2: elevation profiles', details: 'Every saved route now shows its climbs and descents.' },
];

export const docsArticles = [
  ['Download maps for offline use', 'Save an area to your phone before you lose signal.', 'published'],
  ['Import a route from a GPX file', 'Bring in a route you planned somewhere else.', 'published'],
  ['Share a route with your group', 'Send a link that opens on any phone.', 'published'],
  ['Reset your password', 'Get back into your account from the sign-in screen.', 'published'],
  ['Pair the app with a watch', 'See the next turn without taking out your phone.', 'in_review'],
  ['Fix a map that will not load', 'Check your storage, connection, and app version.', 'draft'],
].map(([title, excerpt, stage], index) => ({
  key: `docs-${index}`,
  title,
  excerpt,
  document: body(excerpt, 'Before you start', 'Update to the latest version of the app and sign in to your account.'),
  stage,
}));

export const forms = [
  {
    name: 'Contact the editors',
    slug: 'contact',
    description: 'Story pitches and corrections from readers.',
    settings: { honeypot_field: 'website_url' },
    schema: {
      fields: [
        { key: 'name', label: 'Full name', type: 'text', required: true },
        { key: 'email', label: 'Email address', type: 'email', required: true },
        {
          key: 'topic',
          label: 'Topic',
          type: 'select',
          required: true,
          options: [
            { label: 'Story pitch', value: 'pitch' },
            { label: 'Correction', value: 'correction' },
            { label: 'Something else', value: 'other' },
          ],
        },
        { key: 'message', label: 'Message', type: 'textarea', required: true },
      ],
    },
    email: {
      notify: {
        enabled: true,
        subject: '{topic} from {name}',
        include_answers: true,
        to: [{ type: 'role', value: 'editor' }],
        cc: [{ type: 'address', value: 'pitches@example.com' }],
        bcc: [],
      },
      reply: {
        enabled: true,
        field: 'email',
        reply_to: 'editors@example.com',
        subject: 'We received your message',
        body: {
          type: 'doc',
          content: [
            paragraph('Hello {name},'),
            paragraph('Thanks for writing to us. An editor reads every message and answers within a week.'),
          ],
        },
      },
    },
    responses: [
      { name: 'Hana Sato', email: 'hana.sato@example.com', topic: 'pitch', message: 'I walked the coast path in winter and kept a daily log. Would that interest you?' },
      { name: 'Marek Nowak', email: 'marek.nowak@example.com', topic: 'correction', message: 'The hut warden changed last season, so the phone number in your guide is out of date.' },
      { name: 'Amara Bello', email: 'amara.bello@example.com', topic: 'pitch', message: 'I would love to write about accessible routes in the national park.' },
      { name: 'Jonas Weber', email: 'jonas.weber@example.com', topic: 'other', message: 'Do you offer a printed edition of the route collection?' },
      { name: 'Elif Demir', email: 'elif.demir@example.com', topic: 'pitch', message: 'Interview with the last shepherd in the upper valley, with photographs.' },
      { name: 'Noah Clarke', email: 'noah.clarke@example.com', topic: 'correction', message: 'The bus to the trailhead no longer runs on Sundays.' },
    ],
  },
  {
    name: 'Newsletter sign-up',
    slug: 'newsletter',
    description: 'Monthly route notes for subscribers.',
    settings: {},
    schema: {
      fields: [
        { key: 'email', label: 'Email address', type: 'email', required: true },
        { key: 'consent', label: 'I agree to receive the newsletter', type: 'checkbox', required: true },
      ],
    },
    responses: [
      { email: 'rosa.lopez@example.com', consent: true },
      { email: 'kai.tan@example.com', consent: true },
      { email: 'ines.moreau@example.com', consent: true },
      { email: 'sam.adeyemi@example.com', consent: true },
    ],
  },
];

export const webhooks = [
  {
    name: 'Rebuild the website',
    description: 'Triggers a static rebuild when an article goes live.',
    url: 'https://builds.company.example/hooks/rebuild',
    event_types: ['content.entry.published', 'content.entry.archived'],
  },
  {
    name: 'Search index',
    description: 'Keeps the site search up to date.',
    url: 'https://search.company.example/hooks/index',
    event_types: ['content.entry.published', 'content.entry.updated', 'content.entry.deleted'],
  },
  {
    name: 'Editorial chat',
    description: 'Posts a note when something is ready for review.',
    url: 'https://chat.company.example/hooks/editorial',
    event_types: ['workflow.stage.changed'],
  },
];

// Layered flat landscapes rendered in the browser, so the demo media library
// needs no third-party images.
const palettes = [
  ['#cfe6f5', '#7fb2d6', '#4a7fa8', '#2a4e6e', '#16293d'],
  ['#fbe3c4', '#efb07a', '#c9744f', '#7c4436', '#3a2329'],
  ['#e6eef2', '#b5c9d6', '#7f9cb0', '#4d6b82', '#263a4c'],
  ['#dff0d8', '#9ccb8a', '#5f9c63', '#35684a', '#1b3a2d'],
  ['#f6e0e8', '#d9a3bb', '#a26a92', '#62456f', '#2e2746'],
  ['#fff1c9', '#f3c969', '#c98f3a', '#7f5a2b', '#3b2b1b'],
];

export const mediaItems = [
  { file: 'north-ridge-morning.jpg', alt: 'Layered blue ridges in early morning light', caption: 'North ridge at first light' },
  { file: 'high-route-sunset.jpg', alt: 'Warm sunset over a rocky high route', caption: 'Evening on the high route' },
  { file: 'winter-valley.jpg', alt: 'Pale winter valley under low cloud', caption: 'The valley in March' },
  { file: 'forest-approach.jpg', alt: 'Green forested hills on the approach to the pass', caption: 'Forest approach' },
  { file: 'dusk-over-crest.jpg', alt: 'Violet dusk over a long mountain crest', caption: 'Dusk over the crest' },
  { file: 'dry-country-gold.jpg', alt: 'Golden dry hills under a hazy sky', caption: 'Dry country in late summer' },
  { file: 'lower-slopes.jpg', alt: 'Soft green slopes with a clear pale sky', caption: 'Lower slopes after rain' },
  { file: 'first-snow.jpg', alt: 'Grey-blue peaks after the first snowfall', caption: 'First snow on the peaks' },
];

export function landscapeSvg(index, width = 1600, height = 1067) {
  const colours = palettes[index % palettes.length];
  let seed = index * 97 + 13;
  const random = () => {
    seed = (seed * 16807) % 2147483647;
    return seed / 2147483647;
  };
  const layers = [1, 2, 3, 4].map((layer) => {
    const base = height * (0.34 + layer * 0.14);
    const amplitude = height * (0.13 - layer * 0.018);
    const steps = 9 + layer * 3;
    const points = [];
    for (let step = 0; step <= steps; step += 1) {
      const x = (width / steps) * step;
      const y = base + (random() - 0.5) * amplitude * 2;
      points.push(`${x.toFixed(0)},${y.toFixed(0)}`);
    }
    return `<polygon fill="${colours[layer]}" points="0,${height} ${points.join(' ')} ${width},${height}"/>`;
  });
  const sunX = width * (0.2 + random() * 0.6);
  const sunY = height * (0.16 + random() * 0.14);
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="${height}" viewBox="0 0 ${width} ${height}"><rect width="${width}" height="${height}" fill="${colours[0]}"/><circle cx="${sunX}" cy="${sunY}" r="${height * 0.07}" fill="#ffffff" opacity="0.55"/>${layers.join('')}</svg>`;
}
