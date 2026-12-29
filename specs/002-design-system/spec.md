# Feature Specification: Design system and navigation

**Feature Branch**: `002-design-system`

**Created**: 2026-12-29

**Status**: Draft

**Input**: User description: "Give the web app the look and the frame that the coming features are built in, and carry
the existing account pages over to it without changing what they do: one navigation bar, a white page with near-black
text and large heavy titles, a dark theme, and one colour for each kind of material."

## User Scenarios & Testing *(mandatory)*

Roles: a **user** is anybody with an account, administrators included. A **visitor** is not signed in. The
**maintainer** builds the features that come after this one.

ToneSmith is to answer "I remember the song: where is the tab, where is the lesson, and how do I set my rig for it?"
([roadmap](../../docs/ROADMAP.md#direction)). This feature builds the frame and the look for that. It builds no songs,
no library, no rigs and no import.

### User Story 1 - Everything I do today still works, in the new look (Priority: P1)

A user signs in, changes their settings and signs out. An administrator manages accounts and identity providers. Every
page has the new look, and each task takes the same steps and gives the same answers as before.

**Why this priority**: The account pages are all that the app has. A new look that breaks a sign-in is worse than none.

**Independent Test**: Go through every task of the accounts feature on the new pages, in both themes.

**Acceptance Scenarios**:

1. **Given** a visitor, **When** they open the app, **Then** the sign-in page has the new look and every way to sign in
   that the instance offers works as before.
2. **Given** a user, **When** they open each page of the settings, **Then** all pages share the same titles, buttons,
   fields, lists and messages, and none shows the former look.
3. **Given** an administrator, **When** they manage accounts, invites and identity providers, **Then** every action,
   question and refusal is the same as before.
4. **Given** a form with a refused field, **When** the answer arrives, **Then** the message stands at the field and the
   focus goes there, as before.

---

### User Story 2 - I always know where I am and how to get elsewhere (Priority: P1)

A user sees the same navigation bar on every page. It shows the sections of the app with the current one marked, and
the account menu.

**Why this priority**: The coming features are sections of one app. Without a shared frame each would invent its own way
in and out.

**Independent Test**: From every page, reach the start page, the settings and the account menu, with a mouse, by touch
and with the keyboard only.

**Acceptance Scenarios**:

1. **Given** a user on any page, **When** they look at the top, **Then** they see the product name, the sections that
   exist and the account menu, in the same place on every page.
2. **Given** a user on the start page, **When** they look at the bar, **Then** Songs is marked as the current section,
   by more than colour alone.
3. **Given** a user in the settings, **When** they look at the bar, **Then** no section is marked, and the navigation of
   the settings marks the current page.
4. **Given** that the library, the rigs and the import are not built, **When** a user looks at the bar, **Then** they
   are not listed.
5. **Given** a visitor, **When** they see the sign-in page, **Then** the top bar has the product name and the menu with
   the theme, and there are no sections.
6. **Given** a window 360 px wide, **When** a user opens any page, **Then** the navigation works as FR-006 says and
   nothing scrolls sideways.

---

### User Story 3 - It looks right in the light and in the dark (Priority: P2)

A user follows the theme of their device or chooses light or dark. Both show the same pages with the same order and
emphasis.

**Why this priority**: The choice exists today and must not be lost, but the app is usable in one theme.

**Independent Test**: Open every page in each theme and compare; switch the theme of the device with "System" chosen.

**Acceptance Scenarios**:

1. **Given** no stored choice, **When** a user opens the app, **Then** it follows the device.
2. **Given** a choice made before this feature, **When** the user opens the app after it, **Then** the choice still
   holds.
3. **Given** the dark theme, **When** a page loads, **Then** it never shows the light one first.

---

### User Story 4 - The next feature can be built without inventing a look (Priority: P2)

The maintainer opens the design guide to build the first songs page and finds the rules for the page, the colours of
the kinds of material, and how to show what exists and what is missing.

**Why this priority**: This is what the feature is for in the long run, but no user sees it on the first day.

**Independent Test**: Sketch the song page of the roadmap from the design guide alone, without an undecided colour, size
or pattern.

**Acceptance Scenarios**:

1. **Given** the design guide, **When** the maintainer looks for the colour of a lesson, **Then** it gives one for each
   theme with the text colour on it.
2. **Given** the guide and the app, **When** the two are compared, **Then** they agree: the guide describes nothing that
   the app contradicts, and says which rules wait for a later feature.
3. **Given** the sample page for maintainers, **When** it is opened at 360 px in either theme, **Then** it shows every
   kind of material, something missing, a row of knobs and a list of files to sort, and keeps every rule of the guide.
4. **Given** a colour is changed so that its text can no longer be read well, **When** the checks run, **Then** they
   fail and name the pair.

### Edge Cases

- A long display name does not push the navigation out of the bar or widen the page.
- A phone held sideways has little height: the bottom bar leaves room to read and to type.
- With browser text at 200 %, every section and action stays reachable.
- A user with a login in front of the service has no Sign out, as today; the menu looks whole without it.
- A page that fails to load, a session that ended and an unknown address show the new look too.
- A red or yellow kind colour next to an error or a warning cannot be taken for one: an error and a warning always have
  their own form and words.

## Requirements *(mandatory)*

### Functional Requirements

**Navigation**

- **FR-001**: Every page MUST show one top bar with the product name, the sections and the account menu, in this order;
  FR-006 says where the sections stand in a narrow window.
- **FR-002**: The sections MUST be, in this order, Songs, Library, Rigs and To sort. A section MUST be listed only once
  it is built; with this feature that is Songs, whose page is the start page.
- **FR-003**: The current section MUST be marked visibly and for screen readers, and not by colour alone.
- **FR-004**: Visitors MUST NOT see sections.
- **FR-005**: The account menu MUST keep what it has today: whose account it is, Settings, the theme, Sign out where it
  applies, and the version.
- **FR-006**: In a narrow window, such as a phone, the sections MUST stand in a bar at the bottom of the screen that
  stays there while the page scrolls, each with an icon and its name. In a wider window they stand in the top bar. The
  bottom bar MUST be shown to work with four sections at 360 px before the later ones exist. While there is only one
  section, a narrow window shows no bottom bar.
- **FR-021**: The bottom bar MUST NOT cover what the user needs: the end of every page can be scrolled clear of it, a
  control that takes the focus is not hidden behind it, messages that appear at the bottom stand above it, and it keeps
  clear of the system's own gesture area.
- **FR-007**: The start page MUST say that there are no songs yet and MUST NOT offer an action that does not exist.

**Look**

- **FR-008**: Pages MUST have a white background in the light theme, near-black text, blue for actions, links and what
  is selected, large heavy page titles, and flat surfaces without shadows or gradients.
- **FR-009**: The app MUST use one font of its own, Libre Franklin, on every page and every device, delivered by the
  instance. Text MUST be readable before the font has arrived, and characters that the font lacks MUST still show.
- **FR-010**: Each kind of material (tab, lesson, rig, track, book, note) MUST have one colour with a text colour on it
  in each theme. The light theme starts from the values in the roadmap.
- **FR-011**: A kind colour MUST always stand with the name of the kind, and MUST NOT be used for anything else.
- **FR-012**: The kinds MUST be told apart from each other by their colours when they stand side by side in either theme.
  An error, a warning or a success MUST be told apart from a kind by its form and its words, also where the colours are
  close: a kind is a filled block, a status never is.
- **FR-013**: The dark theme MUST cover every page. The choice of System, Light or Dark MUST work as today, and a stored
  choice MUST be kept.

**What stays**

- **FR-014**: Every task of the accounts feature MUST keep its steps, its texts and its outcome. A text MAY change only
  where the new frame makes it wrong.
- **FR-015**: Every page MUST work at 360 px without scrolling sideways and with the keyboard alone, MUST keep the focus
  visible, MUST have controls at least 44 px high, and MUST keep a contrast of 4.5:1 for text in both themes.
- **FR-016**: The app MUST load nothing from another site, and the security policy that the service sends with its pages
  MUST NOT be loosened.
- **FR-017**: When the feature is complete, every page and component MUST have the new look, and what only the former
  look needed MUST be removed.

**Guide**

- **FR-018**: The design guide MUST be rewritten together with the app: colours of both themes, type, spacing,
  navigation, every shared component, and the checklist for a new page.
- **FR-019**: The guide MUST give the rules that later features need, marked as not used yet: what exists is a filled
  block in the colour of its kind, what is missing is a dashed outline with the one action that fills it, and a knob is
  a dial with its value written below.
- **FR-022**: The rules of FR-019 MUST be shown to work on a sample page with made-up data that passes the same checks as
  every page. The sample MUST NOT be part of the app that is delivered.
- **FR-020**: Automated checks MUST compute the contrast of every pair of text and background in both themes, the kind
  colours included.

## Clarifications

### Session 2026-12-29

- Q: How are the sections reached in a narrow window? → A: By a bar at the bottom of the screen (FR-006, FR-021).
- Q: A font of its own, or the fonts of the device? → A: Libre Franklin, delivered by the instance, so that the app
  looks the same everywhere (FR-009).

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: All tasks of the accounts feature can be completed on the new pages with no more steps than before.
- **SC-002**: Every page passes the automated accessibility check with no violation, in both themes.
- **SC-003**: Every page works at a width of 360 px with nothing cut off and nothing scrolling sideways.
- **SC-004**: From any page, a user reaches any section in one action, and the settings in two.
- **SC-005**: No page causes a request to another site or a violation of the security policy.
- **SC-006**: All pairs of text and background reach a contrast of at least 4.5:1.
- **SC-007**: The first visit on a slow connection stays usable: what the app sends for the sign-in page grows by no
  more than half of what it sends today.
- **SC-008**: The song page of the roadmap can be laid out from the design guide without a decision that it leaves open.

## Assumptions

- The direction was chosen from drafts that the owner reviewed. The drafts are a guide, not a contract: where a draft
  and this specification differ, this specification holds.
- The drafts showed knob dials, coloured blocks for a song, and a list of files to sort. They come with the features
  that use them; here they are only on the sample page (FR-022).
- The service and its interface for programs do not change.
- The logo and the icons of the app stay as they are.
- The app is in English only, as today.
- There is no switch back to the former look.
