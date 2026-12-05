/*
Copyright (C) 2025 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

import React from 'react';
import { Modal, Input, Typography } from '@douyinfe/semi-ui';

const BatchPrefixModal = ({
  showBatchSetPrefix,
  setShowBatchSetPrefix,
  batchSetChannelPrefix,
  batchSetPrefixValue,
  setBatchSetPrefixValue,
  selectedChannels,
  t,
}) => {
  return (
    <Modal
      title={t('批量设置前缀')}
      visible={showBatchSetPrefix}
      onOk={batchSetChannelPrefix}
      onCancel={() => setShowBatchSetPrefix(false)}
      maskClosable={false}
      centered={true}
      size='small'
      className='!rounded-lg'
    >
      <div className='mb-3'>
        <Typography.Text>
          {t('请输入要统一设置的模型前缀（留空并确定可清空所选渠道的前缀）')}
        </Typography.Text>
      </div>
      <Input
        placeholder={t('例如：cursor-')}
        value={batchSetPrefixValue}
        showClear
        onChange={(v) => setBatchSetPrefixValue(v)}
      />
      <div className='mt-4'>
        <Typography.Text type='secondary'>
          {t('已选择 ${count} 个渠道').replace(
            '${count}',
            selectedChannels.length,
          )}
        </Typography.Text>
      </div>
    </Modal>
  );
};

export default BatchPrefixModal;
