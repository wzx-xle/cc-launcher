## ADDED Requirements

### Requirement: the sessions view shortens long working directories from the start

In the project list, the session table's project column, and the selected-project heading, a working directory that does not fit MUST be shortened from the start, keeping its last segment and the separator style of the original path. A backslash-separated Windows path MUST be split and rejoined with `\` and prefixed with `...\`; a slash-separated path MUST keep `.../` and `/`. A path that fits MUST be displayed unchanged, and the full path MUST remain available as a hover title.

#### Scenario: a slash-separated path is shortened from the start

- **WHEN** a working directory such as `~/workspace/golang/daily-report-notice` does not fit the available width
- **THEN** it is displayed as `.../` followed by trailing segments, with the last segment preserved

#### Scenario: a backslash-separated Windows path is shortened from the start

- **WHEN** a working directory such as `D:\WuhuTech\A2026HangYeDaShi\branch_zhong_hai_you\spark_industry_master` does not fit the available width
- **THEN** it is shortened to `...\` followed by trailing backslash-separated segments, the last segment is preserved, and no `/` appears in the displayed value

#### Scenario: both the project list and the session table apply the same rule

- **WHEN** a project records a long Windows working directory
- **THEN** the project list entry and the project column of the session table both display the shortened backslash-styled value, and selecting the project shows the same style in the heading

#### Scenario: a working directory that fits is displayed unchanged

- **WHEN** a working directory fits the available width
- **THEN** it is displayed exactly as reported, including its original separators
