import { useQuery } from "@tanstack/react-query";

import { listSealedSkills } from "@/services/api/skills";
import { useCreationPreferencesStore } from "@/stores/use-creation-preferences-store";
import { useUserStore } from "@/stores/use-user-store";

/** 文本模式的封装技能目录和当前选中项；选中项按账号记在本地创作偏好里，下次打开沿用。 */
export function useSealedSkillSelection() {
    const userId = useUserStore((state) => state.user?.id);
    const catalog = useQuery({ queryKey: ["skills", userId, "sealed"], queryFn: ({ signal }) => listSealedSkills(signal), enabled: Boolean(userId), staleTime: 60_000 });
    const selectedId = useCreationPreferencesStore((state) => state.preferences.text?.sealedSkillId);
    const rememberTextSettings = useCreationPreferencesStore((state) => state.rememberTextSettings);
    return {
        skills: catalog.data,
        selected: catalog.data?.find((skill) => skill.skillId === selectedId),
        /** 传空字符串表示不使用封装技能。 */
        select: (skillId: string) => rememberTextSettings({ sealedSkillId: skillId }),
    };
}
