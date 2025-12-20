document.addEventListener('DOMContentLoaded', () => {

  const checkboxes = document.querySelectorAll('.file-checkbox');
  const selectAll = document.getElementById('select-all');
  const floatingActions = document.getElementById('floating-actions');
  const iconList = document.querySelectorAll('.file-icon');

  const fileIcons = {
    folder: '📁',
    txt: '📄',
    zip: '📦',
    default: '❓',
  };
  // 知名文件
  const extendIcons = { // 全小写 'aa': 'aaa'
  }

  function updateActions() {
    const hasSelected = document.querySelectorAll('.file-checkbox:checked').length > 0;
    floatingActions.classList.toggle('hidden', !hasSelected);
    updateFileIcon();
  }

  function updateFileIcon() {
    iconList.forEach(el => {
      const isDir = el.getAttribute('is-dir') === 'true';
      const fileName = el.getAttribute('file-name') || '';
      let iconHtml;
      if (isDir) {
        iconHtml = fileIcons.folder;
      } else {
        const lower = fileName.toLowerCase();
        if (!!extendIcons[lower]) {
          // 特殊处理无扩展名但知名文件
          iconHtml = extendIcons[lower];
        } else {
          const ext = getFileExt(fileName);
          if (!ext) {
            iconHtml = fileIcons.default;
          } else {
            iconHtml = fileIcons[ext] || fileIcons.default;
          }
        }
      }
      el.innerHTML = iconHtml;
    });
  }
  function getFileExt(filename) {

    if (!filename.includes('.')) return '';

    return filename.split('.').pop().toLowerCase();

  }

  // 全选
  selectAll?.addEventListener('change', () => {
    checkboxes.forEach(cb => cb.checked = selectAll.checked);
    updateActions();
  });

  // 单选
  checkboxes.forEach(cb => {
    cb.addEventListener('change', updateActions);
  });

  // 复制路径
  document.getElementById('copy-path')?.addEventListener('click', () => {
    const paths = Array.from(document.querySelectorAll('.file-checkbox:checked'))
        .map(cb => cb.dataset.url);
    copyToClipboard(paths.join('\n'));
    showToast('路径已复制');
  });

  // 复制链接
  document.getElementById('copy-link')?.addEventListener('click', () => {
    const links = Array.from(document.querySelectorAll('.file-checkbox:checked'))
        .map(cb => window.location.origin + cb.dataset.url);
    copyToClipboard(links.join('\n'));
    showToast('链接已复制');
  });

  // 下载
  document.getElementById('download-btn')?.addEventListener('click', () => {
    const urls = Array.from(document.querySelectorAll('.file-checkbox:checked'))
        .map(cb => cb.dataset.url); // 如 ["/a.txt", "/folder/"]

    if (urls.length === 0) return;

    // 创建表单提交（避免 URL 长度限制）
    const form = document.createElement('form');
    form.method = 'POST';
    form.action = '/download';
    form.style.display = 'none';

    const input = document.createElement('input');
    input.type = 'hidden';
    input.name = 'paths';
    input.value = urls.join(','); // 用逗号分隔
    form.appendChild(input);
    document.body.appendChild(form);
    form.submit();
    showToast('开始下载');
    document.body.removeChild(form);
  });

  // 取消选择
  document.getElementById('cancel-select')?.addEventListener('click', () => {
    checkboxes.forEach(cb => cb.checked = false);
    if (selectAll) selectAll.checked = false;
    updateActions();
  });

  // 工具函数
  function copyToClipboard(text) {
    if (navigator.clipboard) {
      navigator.clipboard.writeText(text);
    } else {
      const ta = document.createElement('textarea');
      ta.value = text;
      document.body.appendChild(ta);
      ta.select();
      document.execCommand('copy');
      document.body.removeChild(ta);
    }
  }

  function showToast(msg) {
    let t = document.getElementById('toast');
    if (!t) {
      t = document.createElement('div');
      t.id = 'toast';
      t.style.cssText = `
        position: fixed; top: 20px; right: 20px;
        background: rgba(0,0,0,0.8); color: white; padding: 8px 16px;
        border-radius: 4px; z-index: 1001; opacity: 0; transition: opacity 0.2s;
      `;
      document.body.appendChild(t);
    }
    t.textContent = msg;
    t.style.opacity = '1';
    setTimeout(() => t.style.opacity = '0', 1500);
  }

  // ===== 排序功能 =====

  let currentSort = { field: 'name', asc: true };

  function sortTable(field) {
    const tableBody = document.querySelector('tbody');
    const rows = Array.from(tableBody.querySelectorAll('tr'));

    // 切换排序方向
    if (currentSort.field === field) {
      currentSort.asc = !currentSort.asc;
    } else {
      currentSort.field = field;
      currentSort.asc = true; // 默认升序
    }

    // 更新指示器
    document.querySelectorAll('.sort-indicator').forEach(el => el.textContent = '');
    const indicator = document.querySelector(`th[data-sort="${field}"] .sort-indicator`);
    indicator.textContent = currentSort.asc ? '↑' : '↓';

    // 获取当前选中项的 URL（用于恢复状态）
    const selectedUrls = new Set();
    document.querySelectorAll('.file-checkbox:checked').forEach(cb => {
      selectedUrls.add(cb.dataset.url);
    });

    // 排序函数
    const sortedRows = rows.sort((a, b) => {
      let valA, valB;

      switch (field) {
        case 'name':
          // 目录排在前面
          const aIsDir = a.classList.contains('dir-row') || a.querySelector('a.dir');
          const bIsDir = b.classList.contains('dir-row') || b.querySelector('a.dir');
          if (aIsDir !== bIsDir) {
            return currentSort.asc ? (aIsDir ? -1 : 1) : (aIsDir ? 1 : -1);
          }
          valA = a.dataset.name.toLowerCase();
          valB = b.dataset.name.toLowerCase();
          break;
        case 'size':
          valA = parseInt(a.dataset.sizeBytes);
          valB = parseInt(b.dataset.sizeBytes);
          break;
        case 'time':
          valA = new Date(a.dataset.modTime);
          valB = new Date(b.dataset.modTime);
          break;
        default:
          return 0;
      }

      if (valA < valB) return currentSort.asc ? -1 : 1;
      if (valA > valB) return currentSort.asc ? 1 : -1;
      return 0;
    });

    // 重新插入行
    sortedRows.forEach(row => tableBody.appendChild(row));

    // 恢复选中状态
    document.querySelectorAll('.file-checkbox').forEach(cb => {
      cb.checked = selectedUrls.has(cb.dataset.url);
    });

    // 更新全选状态
    updateSelectAllState();
  }

// 绑定点击事件
  document.querySelectorAll('th.sortable').forEach(th => {
    th.addEventListener('click', () => {
      const field = th.dataset.sort;
      sortTable(field);
    });
  });

// 辅助：更新全选 checkbox 状态
  function updateSelectAllState() {
    const all = document.querySelectorAll('.file-checkbox');
    const checked = document.querySelectorAll('.file-checkbox:checked');
    const selectAll = document.getElementById('select-all');
    if (selectAll) {
      selectAll.checked = all.length > 0 && all.length === checked.length;
    }
  }
  updateActions(); // 初始化
});