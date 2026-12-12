# Page templates

Copy the skeleton for the page's type. Headings in angle brackets are filled in; the rest stays as
written. Front matter on every page:

```mdx
---
title: <Title>
description: <One sentence: what the page covers.>
---
```

## Tutorial

For the quickstart and other first-success paths. The reader learns by doing; every step shows what
they should see.

```mdx
In this tutorial you <build what>. At the end you have <the result they can open or use>.

## Prerequisites

- <tool, with version>
- <access or account>

## <Verb> <first thing>

<One sentence of context.>

1. <Action>.

   ```bash
   <command>
   ```

   The output is similar to:

   ```text
   <output>
   ```

2. <Action>. <What the reader sees.>

## <Verb> <next thing>

...

## Clean up

<How to stop or remove what the tutorial created.>

## Next steps

- [<Destination title>](<link>)
```

## How-to

For one goal of a reader who already knows the basics. The runbook's When / Do this / Confirm
pattern is this template.

```mdx
<When and why you do this, one or two sentences.>

## Prerequisites

- <role, such as "You are an admin">
- <what must already be set up>

## <Verb> <object>

To <goal>:

1. <Action>. <Result.>
2. <Action>. <Result.>

<If there are alternatives, one sentence each: "From a terminal, run ...". Do not add a section per
interface unless each takes several steps.>

## Confirm it worked

<What to check, and what it shows.>

## Next steps

- [<Destination title>](<link>)
```

## Concept

For what a thing is, how it behaves and why. Opinion and trade-offs are welcome; steps are not.

```mdx
<What it is, in one or two sentences, in terms a member or operator already knows.>

## <Noun phrase: the main behaviour>

<Short paragraphs. A diagram if it saves three paragraphs.>

## <Noun phrase: a rule or trade-off>

<Why it works this way, and what that means for the reader.>

## Related topics

- [<Destination title>](<link>)
```

## Reference

For lookup. Austere and complete; structure mirrors the product. Hand-written reference is rare:
prefer [generated reference](README.md#3-generated-reference).

```mdx
<One sentence of scope. For generated pages: "Generated from dropshelf core at <commit>.">

## <Group, such as a config section or a command group>

| Key | Type | Default | Description |
| --- | --- | --- | --- |
| `<key>` | <type> | `<default>` or required | <One sentence.> |

<Optional example block, introduced by a sentence.>
```

CLI command entries: summary, synopsis, flags table (Flag, Default, Description), examples first,
exit codes. API overview pages: base URL, authentication, errors, pagination, limits, versioning.

## Troubleshooting

For symptoms. One entry per error or symptom; a page per area once it has five or more.

```mdx
When <running or using area>, you might see the following problems.

## <Error: `short message`, or the symptom in a few words>

<Where it appears:>

```text
<the full message>
```

This happens when <cause, one sentence>.

To fix it:

1. <Action>.

<Or, for a temporary fix: "The workaround is ...">
```
