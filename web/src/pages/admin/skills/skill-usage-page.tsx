import { useQuery } from "@tanstack/react-query";
import { Button, DatePicker, Table } from "antd";
import type { ColumnsType } from "antd/es/table";
import dayjs from "dayjs";
import { Download, RefreshCw } from "lucide-react";
import { useMemo, useState } from "react";

import { Select } from "@/components/ui/base/select";
import { formatCredits } from "@/constant/credits";
import { getSkillUsageSummary, listSkillUsageRecords, skillUsageExportURL, type SkillUsageRecord, type SkillUsageSummaryItem } from "@/services/api/skill-usage";
import { AdminPageFrame } from "../components/admin-shell";
import { AdminDataTable, AdminTableEmpty, PaginationBar } from "../components/admin-ui";
import { AdminRecordCell, AdminRecordTime } from "../ui/record";

const pageSizes = [20, 50, 100];
const sourceLabels: Record<SkillUsageRecord["source"], string> = { web: "网页", cli: "CLI" };

function formatShareRate(basisPoints: number) {
    return `${(basisPoints / 100).toLocaleString("zh-CN", { maximumFractionDigits: 2 })}%`;
}

const summaryColumns: ColumnsType<SkillUsageSummaryItem> = [
    { key: "skill", title: "技能", render: (_, item) => <AdminRecordCell primary={item.skillName} secondary={item.skillId} /> },
    { key: "partner", title: "分成方", width: 180, render: (_, item) => item.sharePartner || "—" },
    { key: "rate", title: "分成比例", width: 100, align: "right", render: (_, item) => <span className="tabular-nums">{formatShareRate(item.shareBasisPoints)}</span> },
    { key: "calls", title: "结算笔数", width: 100, align: "right", render: (_, item) => <span className="tabular-nums">{item.calls.toLocaleString("zh-CN")}</span> },
    { key: "fee", title: "技能费合计（积分）", width: 160, align: "right", render: (_, item) => <span className="tabular-nums">{formatCredits(item.feeMicrocredits)}</span> },
    { key: "share", title: "分成合计（积分）", width: 160, align: "right", render: (_, item) => <span className="tabular-nums">{formatCredits(item.shareMicrocredits)}</span> },
];

const recordColumns: ColumnsType<SkillUsageRecord> = [
    { key: "createdAt", title: "时间", width: 120, render: (_, record) => <AdminRecordTime value={record.createdAt} /> },
    { key: "skill", title: "技能", render: (_, record) => <span className="truncate">{record.skillName}</span> },
    { key: "partner", title: "分成方", width: 140, render: (_, record) => record.sharePartner || "—" },
    { key: "user", title: "用户", width: 160, render: (_, record) => <span className="truncate">{record.userAccount}</span> },
    { key: "model", title: "模型", width: 160, render: (_, record) => <span className="truncate">{record.modelCode}</span> },
    { key: "source", title: "来源", width: 72, render: (_, record) => sourceLabels[record.source] },
    { key: "fee", title: "技能费（积分）", width: 120, align: "right", render: (_, record) => <span className="tabular-nums">{formatCredits(record.feeMicrocredits)}</span> },
    { key: "rate", title: "分成比例", width: 90, align: "right", render: (_, record) => <span className="tabular-nums">{formatShareRate(record.shareBasisPoints)}</span> },
    { key: "share", title: "分成金额（积分）", width: 130, align: "right", render: (_, record) => <span className="tabular-nums">{formatCredits(record.shareMicrocredits)}</span> },
    {
        key: "task",
        title: "任务 ID",
        width: 200,
        render: (_, record) => (
            <span className="truncate font-mono text-xs" title={record.taskId}>
                {record.taskId}
            </span>
        ),
    },
];

/** 技能分成：封装技能按月对账，汇总给分成方结算，明细逐笔可查，CSV 由后端直接生成。 */
export default function AdminSkillUsagePage() {
    const [month, setMonth] = useState(() => dayjs());
    const [skillId, setSkillId] = useState("");
    const [page, setPage] = useState(1);
    const [pageSize, setPageSize] = useState(20);
    const monthKey = month.format("YYYY-MM");

    const summary = useQuery({ queryKey: ["admin", "skill-usage", "summary", monthKey], queryFn: ({ signal }) => getSkillUsageSummary(monthKey, signal) });
    const records = useQuery({
        queryKey: ["admin", "skill-usage", "records", monthKey, skillId, page, pageSize],
        queryFn: ({ signal }) => listSkillUsageRecords({ month: monthKey, skillId, page, pageSize }, signal),
    });
    const skillOptions = useMemo(() => [{ value: "", label: "全部技能" }, ...(summary.data?.items ?? []).map((item) => ({ value: item.skillId, label: item.skillName }))], [summary.data]);
    const totals = summary.data?.totals;

    return (
        <AdminPageFrame
            title="技能分成"
            description="按月汇总已结算的技能费。同一会话同一技能只结算一次，续聊和内部导航不重复计入。"
            scroll
            actions={
                <>
                    <DatePicker
                        picker="month"
                        allowClear={false}
                        aria-label="对账月份"
                        value={month}
                        onChange={(date) => {
                            if (!date) return;
                            setMonth(date);
                            setSkillId("");
                            setPage(1);
                        }}
                    />
                    <Button icon={<Download className="size-4" />} href={skillUsageExportURL(monthKey)} download={`技能分成-${monthKey}.csv`}>
                        导出 CSV
                    </Button>
                    <Button icon={<RefreshCw className="size-4" />} loading={summary.isFetching || records.isFetching} onClick={() => void Promise.all([summary.refetch(), records.refetch()])}>
                        刷新
                    </Button>
                </>
            }
        >
            <div className="flex flex-col gap-6">
                <section className="admin-record-section" aria-label="月度汇总">
                    <h2>{`${monthKey} 汇总`}</h2>
                    <AdminDataTable<SkillUsageSummaryItem>
                        empty={summary.error ? <AdminTableEmpty title="汇总读取失败" description={summary.error.message} /> : <AdminTableEmpty title="本月没有技能费结算" />}
                        skeletonColumns={summaryColumns.length}
                        skeletonRows={3}
                        table={{
                            className: "app-data-table",
                            size: "small",
                            rowKey: "skillId",
                            loading: summary.isPending,
                            columns: summaryColumns,
                            dataSource: summary.data?.items ?? [],
                            pagination: false,
                            scroll: { x: 860 },
                            summary: () =>
                                totals && summary.data?.items.length ? (
                                    <Table.Summary.Row>
                                        <Table.Summary.Cell index={0} colSpan={3}>
                                            <strong>总计</strong>
                                        </Table.Summary.Cell>
                                        <Table.Summary.Cell index={3} align="right">
                                            <strong className="tabular-nums">{totals.calls.toLocaleString("zh-CN")}</strong>
                                        </Table.Summary.Cell>
                                        <Table.Summary.Cell index={4} align="right">
                                            <strong className="tabular-nums">{formatCredits(totals.feeMicrocredits)}</strong>
                                        </Table.Summary.Cell>
                                        <Table.Summary.Cell index={5} align="right">
                                            <strong className="tabular-nums">{formatCredits(totals.shareMicrocredits)}</strong>
                                        </Table.Summary.Cell>
                                    </Table.Summary.Row>
                                ) : null,
                        }}
                    />
                </section>
                <section className="admin-record-section" aria-label="结算明细">
                    <h2>结算明细</h2>
                    <AdminDataTable<SkillUsageRecord>
                        toolbar={
                            <Select
                                className="w-56"
                                ariaLabel="按技能筛选"
                                value={skillId}
                                options={skillOptions}
                                onChange={(value) => {
                                    setSkillId(value);
                                    setPage(1);
                                }}
                            />
                        }
                        empty={records.error ? <AdminTableEmpty title="明细读取失败" description={records.error.message} /> : <AdminTableEmpty filtered={Boolean(skillId)} title="没有结算记录" />}
                        footer={
                            <PaginationBar
                                alwaysShow
                                current={page}
                                pageSize={pageSize}
                                total={records.data?.total ?? 0}
                                pageSizeOptions={pageSizes}
                                onChange={(next, size) => {
                                    setPage(size !== pageSize ? 1 : next);
                                    setPageSize(size);
                                }}
                            />
                        }
                        skeletonColumns={recordColumns.length}
                        table={{ className: "app-data-table", size: "small", rowKey: "id", loading: records.isPending, columns: recordColumns, dataSource: records.data?.items ?? [], pagination: false, scroll: { x: 1300 } }}
                    />
                </section>
            </div>
        </AdminPageFrame>
    );
}
