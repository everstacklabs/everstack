import { LucideIcon } from "lucide-react";
import { ComponentType, SVGProps } from "react";
import { type IconifyIcon } from "@iconify/react";

export type Icon = LucideIcon | ComponentType<SVGProps<SVGSVGElement>> | IconifyIcon;
export * as Iconify from "@iconify/react";
export * from "lucide-react";
export {
  SiAstro,
  SiDjango,
  SiExpress,
  SiFastapi,
  SiFlask,
  SiNextdotjs,
  SiNodedotjs,
  SiNuxt,
  SiPostgresql,
  SiReact,
  SiRedis,
  SiSvelte,
  SiVite,
  SiVuedotjs,
} from "@icons-pack/react-simple-icons";
