import { Card as FumadocsCard, Cards, type CardProps } from 'fumadocs-ui/components/card';
import { icons, type LucideIcon } from 'lucide-react';
import { createElement } from 'react';
import { ApiSurfaceChart } from './viz/api-surface';
import * as diagrams from './viz/diagrams';
import { RoleMatrix, RolePermissionCounts } from './viz/role-matrix';

const iconsByName = new Map<string, LucideIcon>(Object.entries(icons));

/** Takes the icon by name, because Astro cannot pass JSX as a prop from MDX to React. */
function Card({ icon, ...props }: Omit<CardProps, 'icon'> & { icon?: string }) {
  const iconComponent = icon ? iconsByName.get(icon) : undefined;
  if (icon && !iconComponent) throw new Error(`Unknown lucide icon "${icon}" on the card "${props.title}".`);
  return <FumadocsCard {...props} icon={iconComponent && createElement(iconComponent)} />;
}

/** MDX components rendered to HTML at build time, without JavaScript in the browser. */
export const staticComponents = {
  ...diagrams,
  ApiSurfaceChart,
  Card,
  Cards,
  RoleMatrix,
  RolePermissionCounts,
};
