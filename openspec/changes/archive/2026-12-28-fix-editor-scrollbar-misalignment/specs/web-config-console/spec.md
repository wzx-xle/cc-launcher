## ADDED Requirements

### Requirement: the editor's highlighted layer stays aligned with the text layer while scrolling

The editor MUST keep its highlighted layer and its text area at the same scroll position. When the text area displays a scrollbar — horizontal, vertical, or both — the space occupied by the scrollbar MUST NOT make the highlighted layer's maximum scroll offsets smaller than the text area's. Scrolling to the far right or the bottom MUST keep the highlighted text aligned with the text and the selection of the text area.

#### Scenario: both scrollbars are visible and the editor is scrolled to the bottom-right

- **WHEN** the edited content is both wider and taller than the editor so that horizontal and vertical scrollbars are visible, and the user scrolls to the bottom-right corner
- **THEN** the highlighted layer and the text area report the same scroll position, and the bottom-most text and the selection highlight line up

#### Scenario: a single scrollbar does not change the other axis

- **WHEN** only one scrollbar is visible and the editor scrolls along that axis
- **THEN** the highlighted layer follows the text area's scroll position with no offset
