import { LucideIcon } from "lucide-react";
import { ComponentType, SVGProps } from "react";
import { type IconifyIcon } from "@iconify/react/dist/iconify.cjs";

export type Icon = LucideIcon | ComponentType<SVGProps<SVGSVGElement>> | IconifyIcon;
export * as Iconify from "@iconify/react/dist/iconify.cjs";
export * from "lucide-react";