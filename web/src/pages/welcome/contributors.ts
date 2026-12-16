import { parseContributors } from "./contributors-parse";

const contributorAvatarModules = import.meta.glob("../../../../assets/user-*", {
    eager: true,
    import: "default",
    query: "?url",
}) as Record<string, string>;

export type { WelcomeContributor } from "./contributors-parse";

export const welcomeContributors = parseContributors(__CONTRIBUTOR_CREDITS__, (avatarPath) => contributorAvatarModules[`../../../../${avatarPath}`]);
