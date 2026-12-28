export const ALLOWED_LOCALES: Set<string>;
export function pruneLocalesInDir(dir: string): { kept: string[]; removed: string[] };
export default function afterPack(context: {
  appOutDir?: string;
  electronPlatformName?: string;
  packager?: { appInfo?: { productFilename?: string } };
}): Promise<void>;
