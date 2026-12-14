import React, {useEffect, useMemo, useRef} from 'react';

import {runInAction} from 'mobx';
import {observer, useLocalObservable} from 'mobx-react-lite';

import {SelectItem} from 'primereact/selectitem';

import SBDialog from '@sb/components/common/sb-dialog/sb-dialog';
import SBDropdown, {
  SBDropdownRef,
} from '@sb/components/common/sb-dropdown/sb-dropdown';
import SBInput, {SBInputRef} from '@sb/components/common/sb-input/sb-input';
import TopologyTypeChoice from '@sb/components/editor-page/topology-edit-dialog/topology-type-choice';
import {TopologyDocument} from '@sb/lib/editor/document/topology-document';
import {serializeAnnotations} from '@sb/lib/format/annotations-format';
import {
  useCollectionStore,
  useEditorTabStore,
  useServerConfig,
  useStatusMessages,
  useTopologyStore,
} from '@sb/lib/stores/root-store';
import {createTopologyTemplate} from '@sb/lib/topology-template';
import {DialogAction, DialogState} from '@sb/lib/utils/hooks';
import {fetchSyncUrl} from '@sb/lib/utils/utils';
import {If} from '@sb/types/control';
import {Topology, TopologyIn, TopologyType} from '@sb/types/domain/topology';
import {ErrorCodes} from '@sb/types/error-codes';

export interface TopologyEditDialogState {
  // Set to null if the dialog is meant to add a new topology
  topology: Topology | null;

  collectionId: string | null;
  action: DialogAction;
}

interface TopologyEditDialogProps {
  dialogState: DialogState<TopologyEditDialogState>;

  onCreated: (topologyId: string) => void;
}

/**
 * Object that holds all editable properties of a topology (via dialog).
 */
interface TopologyEdit {
  name: string;
  syncUrl: string;
  collectionId: string;

  // Only chosen when the topology is added
  type: TopologyType;
}

const TopologyEditDialog = observer((props: TopologyEditDialogProps) => {
  const editingTopology = useLocalObservable<TopologyEdit>(() => ({
    name: props.dialogState.state?.topology?.definition.name ?? '',
    syncUrl: props.dialogState.state?.topology?.syncUrl ?? '',
    collectionId: props.dialogState.state?.collectionId ?? '',
    type: props.dialogState.state?.topology?.type ?? TopologyType.Containerlab,
  }));

  const topologyStore = useTopologyStore();
  const tabStore = useEditorTabStore();
  const collectionStore = useCollectionStore();
  const notificationStore = useStatusMessages();
  const serverConfig = useServerConfig();

  const topologyNameRef = useRef<SBInputRef>(null);
  const topologySyncUrlRef = useRef<SBInputRef>(null);
  const collectionDropdownRef = useRef<SBDropdownRef>(null);

  // Reset as soon as the dialog opens. onShow only runs once it has faded in,
  // when a collection may be picked already.
  useEffect(() => {
    if (!props.dialogState.isOpen) return;

    runInAction(() => {
      editingTopology.name =
        props.dialogState.state?.topology?.definition.name ?? '';
      editingTopology.syncUrl =
        props.dialogState.state?.topology?.syncUrl ?? '';
      editingTopology.collectionId =
        props.dialogState.state?.collectionId ?? '';
      editingTopology.type =
        props.dialogState.state?.topology?.type ?? TopologyType.Containerlab;
    });
  }, [props.dialogState.isOpen, props.dialogState.state]);

  function onShow() {
    topologyNameRef.current?.input.current?.focus();
  }

  function getDefaultName() {
    const name = props.dialogState.state?.topology?.definition.name ?? '';

    return props.dialogState.state?.action === DialogAction.Duplicate
      ? topologyStore.createDuplicateName(name)
      : name;
  }

  function onNameChange(_: string, isImplicit: boolean) {
    if (!isImplicit) void onSubmit();
  }

  function onSyncUrlChange(_: string, isImplicit: boolean) {
    if (!isImplicit) void onSubmit();
  }

  function hasChanges() {
    return (
      (props.dialogState.state?.topology?.definition.name ?? '') !==
        editingTopology.name ||
      props.dialogState.state?.topology?.syncUrl !== editingTopology.syncUrl ||
      props.dialogState.state?.collectionId !== editingTopology.collectionId
    );
  }

  async function onSubmit() {
    if (!props.dialogState.state) return;

    runInAction(() => {
      editingTopology.name = topologyNameRef.current!.input.current!.value;
      editingTopology.syncUrl =
        topologySyncUrlRef.current!.input.current!.value;
    });

    if (editingTopology.name === '') {
      topologyNameRef.current?.setValidationError("Name can't be empty");
      return;
    }

    if (editingTopology.collectionId === '') {
      collectionDropdownRef.current?.setValidationError(
        "You didn't select a collection",
      );
      return;
    }

    if (props.dialogState.state.action === DialogAction.Edit) {
      if (!hasChanges()) {
        props.dialogState.close();
        return;
      }

      if (
        editingTopology.syncUrl &&
        editingTopology.syncUrl !== props.dialogState.state.topology!.syncUrl
      ) {
        const [validationError] = await fetchSyncUrl(editingTopology.syncUrl);
        if (validationError !== null) {
          topologySyncUrlRef.current?.setValidationError(validationError);
          return;
        }
      }

      const newTopologyDefinition =
        props.dialogState.state.topology!.definition.setName(
          editingTopology.name,
        );

      const updatedTopology: TopologyIn = {
        definition: newTopologyDefinition.toString(),
        syncUrl: editingTopology.syncUrl,
        collectionId: editingTopology.collectionId,
      };
      void updateTopology(
        props.dialogState.state.topology!.id,
        updatedTopology,
      );
    } else if (props.dialogState.state.action === DialogAction.Add) {
      const newTopology: TopologyIn = {
        ...createTopologyTemplate(editingTopology.name, editingTopology.type),
        type: editingTopology.type,
        collectionId: editingTopology.collectionId,
        syncUrl: '',
      };
      void addNewTopology(newTopology);
    } else if (props.dialogState.state.action === DialogAction.Duplicate) {
      const currentTopology = props.dialogState.state.topology!;

      const newTopologyDefinition = currentTopology.definition.setName(
        editingTopology.name,
      );

      const newTopology: TopologyIn = {
        type: currentTopology.type,
        definition: newTopologyDefinition.toString(),
        annotations: serializeAnnotations(currentTopology.annotations),
        syncUrl: editingTopology.syncUrl,
        collectionId: editingTopology.collectionId,
      };
      void addNewTopology(newTopology);
    }
  }

  async function updateTopology(
    topologyId: string,
    updatedTopology: TopologyIn,
  ) {
    const result = await topologyStore.update(topologyId, updatedTopology);

    if (result.isErr()) {
      if (result.error.code === ErrorCodes.ErrorTopologyExists) {
        topologyNameRef.current?.setValidationError(
          'A topology with that name already exists.',
        );
      } else if (result.error.code === ErrorCodes.ErrorInvalidTopologyName) {
        topologyNameRef.current?.setValidationError(
          'This name contains illegal characters.',
        );
      } else {
        notificationStore.error(
          result.error.message,
          'Failed to edit topology',
        );
      }
    } else {
      // An open tab with unsaved changes keeps them under the new name
      const document = tabStore.find(topologyId);
      if (document instanceof TopologyDocument && updatedTopology.definition) {
        const name = topologyStore.lookup.get(topologyId)?.definition.name;
        if (name) document.applyRename(name);
      }

      notificationStore.success('Topology has been updated successfully.');
      props.dialogState.close();
    }
  }

  async function addNewTopology(newTopology: TopologyIn) {
    const result = await topologyStore.add<string>(newTopology);
    if (!result.isErr()) {
      notificationStore.success('Topology has been created successfully.');
      props.onCreated(result.data.payload);
      props.dialogState.close();

      return;
    }

    if (result.error.code === ErrorCodes.ErrorTopologyExists) {
      topologyNameRef.current?.setValidationError(
        'A topology with that name already exists in this collection.',
      );
    } else if (result.error.code === ErrorCodes.ErrorInvalidTopologyName) {
      topologyNameRef.current?.setValidationError(
        'This name contains illegal characters.',
      );
    } else {
      notificationStore.error(
        result.error.message,
        'Failed to update topology',
      );
    }
  }

  const collectionOptions: SelectItem[] = useMemo(() => {
    return collectionStore.data
      .filter(
        collection =>
          collectionStore.canWriteIn(collection.id) ||
          collection.id === props.dialogState.state?.collectionId,
      )
      .map(collection => ({
        label: collection.name,
        value: collection.id,
      }));
  }, [topologyStore.data, collectionStore.data]);

  function getDialogHeader(): string {
    if (!props.dialogState.state) return '';

    switch (props.dialogState.state.action) {
      case DialogAction.Add:
        return 'Add topology';
      case DialogAction.Edit:
        return 'Edit topology';
      case DialogAction.Duplicate:
        return 'Duplicate topology';
    }
  }

  return (
    <SBDialog
      onClose={props.dialogState.close}
      isOpen={props.dialogState.isOpen}
      headerTitle={getDialogHeader()}
      className="sb-edit-dialog"
      submitLabel="Apply"
      onSubmit={onSubmit}
      onShow={onShow}
    >
      <div className="flex flex-column gap-4">
        <SBInput
          ref={topologyNameRef}
          onValueSubmit={onNameChange}
          defaultValue={getDefaultName()}
          placeholder="e.g. OSPF Lab"
          id="topology-edit-name"
          label="Name"
        />
        <If
          condition={
            props.dialogState.state?.action === DialogAction.Add &&
            serverConfig?.deployment.netlab.enabled
          }
        >
          <TopologyTypeChoice
            value={editingTopology.type}
            onChange={type => (editingTopology.type = type)}
          />
        </If>
        <SBInput
          ref={topologySyncUrlRef}
          onValueSubmit={onSyncUrlChange}
          defaultValue={props.dialogState.state?.topology?.syncUrl ?? ''}
          placeholder="e.g. https://example.com/topology.yaml"
          id="topology-edit-syncurl"
          label="Sync URL"
        />

        <SBDropdown
          ref={collectionDropdownRef}
          id="edit-topology-collection"
          label="Collection"
          placeholder="Select a collection"
          icon={<span className="material-symbols-outlined">inventory_2</span>}
          hasFilter={false}
          useSelectTemplate={true}
          useItemTemplate={true}
          value={editingTopology.collectionId}
          options={collectionOptions}
          emptyMessage="No collections found"
          onValueSubmit={collectionId =>
            (editingTopology.collectionId = collectionId)
          }
        />
      </div>
    </SBDialog>
  );
});

export default TopologyEditDialog;
