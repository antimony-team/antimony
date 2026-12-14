import {Page} from '@playwright/test';

import {netlabDefinition} from '../fixtures/api';
import {expect, test, Topology} from '../fixtures/test';
import {graphEdges, nodeModelPosition} from '../helpers/cytoscape';
import {Dialog, menuItem} from '../pages/dialogs';
import {EditorPage} from '../pages/editor-page';

/*
 * netlab topologies in the editor. netlab generates the graph from the saved topology on the server
 * (netlab create, nothing is deployed). The graph lays out the generated nodes and adds nodes and links
 * to the topology, but doesn't change the generated ones.
 */

/** Opens a netlab topology and lets netlab generate its graph. */
async function openGenerated(
  page: Page,
  topology: Topology,
): Promise<EditorPage> {
  const editor = new EditorPage(page);
  await editor.open(topology.id, topology.name);
  await editor.editor.generate.click();
  await editor.graph.waitForNodes(topology.nodes.length);
  return editor;
}

/** The topology file as the server has it now. */
async function savedDefinition(
  api: {getTopology: (id: string) => Promise<{definition: string}>},
  topology: Topology,
): Promise<string> {
  return (await api.getTopology(topology.id)).definition;
}

test('a netlab topology can be added with the type choice', async ({
  page,
  api,
  createTopology,
  uniqueName,
}) => {
  // The explorer only lists collections with a topology
  const {collection} = await createTopology();
  const name = uniqueName('topology');
  const editor = new EditorPage(page);
  await editor.goto();

  await editor.explorer.menu(collection.name, 'New topology');
  const dialog = editor.explorer.topologyDialog('Add topology');
  await editor.explorer.waitForDialogCollection(dialog, collection.name);
  await dialog.fill('Name', name);
  // The card's name is its title followed by its description
  await dialog.root
    .getByRole('group', {name: 'Type'})
    .getByRole('radio', {name: /^netlab /})
    .check();
  await dialog.submit('Apply');

  await editor.explorer.expand(collection.name);
  await expect(editor.explorer.row(name)).toBeVisible();
  const created = (await api.getTopologies()).find(t =>
    t.definition.includes(`name: ${name}`),
  );
  expect(created?.type).toBe('netlab');
  // New netlab topologies start from a template with two FRR routers
  expect(created?.definition).toContain('defaults.device: frr');
  await api.deleteTopology(created!.id);
});

test('generating a netlab topology draws the nodes netlab generated', async ({
  page,
  createTopology,
}) => {
  const topology = await createTopology({type: 'netlab'});
  const editor = new EditorPage(page);
  await editor.open(topology.id, topology.name);
  // Without a graph, there's nothing to deploy and nothing to edit in the graph
  await expect(editor.netlab.empty).toBeVisible();
  await expect(editor.editor.deploy).toBeDisabled();
  await expect(editor.graph.toolbar).toBeHidden();
  await expect(editor.graph.zoomLevel).toBeHidden();

  await editor.netlab.empty
    .getByRole('button', {name: 'Generate topology'})
    .click();

  await editor.graph.waitForNodes(2);
  expect(await graphEdges(editor.graph.canvas)).toContainEqual(['r1', 'r2']);
  await expect(editor.netlab.empty).toBeHidden();
  await expect(editor.editor.deploy).toBeEnabled();
  await expect(editor.graph.toolbar).toBeVisible();
  await expect(editor.graph.zoomLevel).toBeVisible();
  // The containerlab topology netlab generated can be read next to the topology
  await editor.editor.switchFile('containerlab topology');
  await expect
    .poll(() => editor.editor.text())
    .toMatch(/nodes:[\s\S]*r1:[\s\S]*r2:/);
});

test('Generate needs the topology saved and has nothing to do once it is up to date', async ({
  page,
  createTopology,
}) => {
  const topology = await createTopology({type: 'netlab'});
  const editor = new EditorPage(page);
  await editor.open(topology.id, topology.name);
  await expect(editor.editor.generate).toBeEnabled();

  await editor.editor.setText(
    netlabDefinition(topology.name, ['r1', 'r2', 'r3']),
  );
  await expect(editor.editor.generate).toBeDisabled();

  await editor.editor.save.click();
  await editor.editor.generate.click();
  await editor.graph.waitForNodes(3);
  await expect(editor.editor.generate).toBeDisabled();
});

test('a saved change marks the graph outdated until it is generated again', async ({
  page,
  createTopology,
}) => {
  const topology = await createTopology({type: 'netlab'});
  const editor = await openGenerated(page, topology);
  await expect(editor.netlab.outdated).toBeHidden();

  await editor.editor.setText(
    netlabDefinition(topology.name, ['r1', 'r2', 'r3']),
  );
  await editor.editor.save.click();
  await expect(editor.netlab.outdated).toBeVisible();

  await editor.netlab.regenerate.click();
  await editor.graph.waitForNodes(3);
  await expect(editor.netlab.outdated).toBeHidden();
});

test("netlab's errors are shown with its output and marked in the code", async ({
  page,
  createTopology,
}) => {
  const topology = await createTopology({
    type: 'netlab',
    definition: name =>
      netlabDefinition(name).replace(
        '  r2:\n',
        '  r2:\n    device: nosuchdevice\n',
      ),
  });
  const editor = new EditorPage(page);
  await editor.open(topology.id, topology.name);

  await editor.editor.generate.click();

  await expect(editor.netlab.output).toContainText('netlab create failed');
  await expect(editor.netlab.output).toContainText('nosuchdevice');
  await expect(editor.netlab.errors).toHaveText('netlab: 1 error');
  await expect(editor.editor.errorMarkers.first()).toBeVisible();

  // A fixed topology generates and the errors go away
  await editor.editor.setText(netlabDefinition(topology.name));
  await editor.editor.save.click();
  await editor.editor.generate.click();
  await editor.graph.waitForNodes(2);
  await expect(editor.netlab.output).toBeHidden();
  await expect(editor.netlab.errors).toBeHidden();
  await expect(editor.editor.errorMarkers).toHaveCount(0);
});

test('nodes and links added in the graph are written to the topology', async ({
  page,
  api,
  createTopology,
}) => {
  const topology = await createTopology({type: 'netlab'});
  const editor = await openGenerated(page, topology);
  const {graph} = editor;

  await graph.tool('Add node').click();
  const dialog = new Dialog(page, 'Add node');
  await dialog.fill('Name', 'r3');
  await dialog.submit('Save');
  await editor.editor.save.click();
  await expect.poll(() => savedDefinition(api, topology)).toMatch(/^ {2}r3:/m);

  // The graph shows the new node once netlab generated it
  await editor.netlab.regenerate.click();
  await graph.waitForNodes(3);
  await graph.nodeMenu('r2', 'Connect');
  await graph.clickNode('r3');
  await editor.editor.save.click();
  await expect.poll(() => savedDefinition(api, topology)).toMatch(/^- r2-r3$/m);
});

test('a dragged node keeps its new position after saving', async ({
  page,
  api,
  createTopology,
}) => {
  const topology = await createTopology({type: 'netlab'});
  const editor = await openGenerated(page, topology);
  const {graph} = editor;
  const at = await graph.nodeAt('r1');

  await graph.drag(at, {x: at.x, y: at.y + 120});

  const after = (await nodeModelPosition(graph.canvas, 'r1'))!;
  await editor.editor.save.click();
  await expect(editor.editor.unsavedDot).toBeHidden();
  await expect
    .poll(
      async () =>
        (await api.getAnnotations(topology.id)).nodeAnnotations?.find(
          node => node.id === 'r1',
        )?.position?.y,
    )
    .toBeCloseTo(after.y, -1);
});

test('the generated files can be deleted and generated again', async ({
  page,
  createTopology,
}) => {
  const topology = await createTopology({type: 'netlab'});
  const editor = await openGenerated(page, topology);
  await editor.explorer.expand(topology.collection.name);

  await editor.explorer.menu(topology.name, 'Delete generated files');

  await expect(editor.netlab.empty).toBeVisible();
  await expect(editor.editor.deploy).toBeDisabled();
  await editor.editor.generate.click();
  await editor.graph.waitForNodes(2);
});

test('a member who can not edit a netlab topology can not generate it', async ({
  createTopology,
  loginAs,
}) => {
  const topology = await createTopology({type: 'netlab'});
  const user = await loginAs({collections: [topology.collection]});
  const editor = new EditorPage(user.page);

  await editor.open(topology.id, topology.name);

  await expect(editor.editor.generate).toBeDisabled();
  // Nor delete what netlab generated
  await editor.explorer.expand(topology.collection.name);
  await editor.explorer.row(topology.name).click({button: 'right'});
  await expect(menuItem(user.page, 'Download YAML')).toBeVisible();
  await expect(menuItem(user.page, 'Delete generated files')).toHaveCount(0);
});
