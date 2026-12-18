//! TSF candidate handoff shared by desktop editors and UI-less game hosts.
//!
//! Follow Microsoft's UIElement contract (also used by Weasel and SampleIME):
//! publish before Begin, honor the host's display choice, and invalidate before
//! End. No State/Frame borrow may cross a host COM call, which can reenter us.
use super::*;
use std::cell::Cell;
use windows::core::BSTR;
use windows::Win32::Foundation::{E_FAIL, E_INVALIDARG, E_POINTER};
use windows::Win32::UI::TextServices::*;

const CANDIDATE_GUID: GUID = GUID::from_u128(0xa6aa227f_0775_48f6_b2c8_d0b26ff25456);

struct Snapshot {
    owner: Weak<RefCell<State>>,
    context: Option<ITfContext>,
    frame: RefCell<Frame>,
    selection: Cell<u32>,
    pages: RefCell<Vec<u32>>,
    active: Cell<bool>,
    /// The host's latest answer from BeginUIElement or Show.
    show: Cell<bool>,
}

impl Snapshot {
    /// pbShow=FALSE only means the host *may* draw. CUAS bridges and some games
    /// (World of Warships, issue #47) answer FALSE and draw nothing, so we keep
    /// our popup unless the user chose to trust that answer.
    fn ime_draws(&self) -> bool {
        self.show.get() || !self.frame.borrow().host_candidate_ui
    }
}

pub(super) struct Session {
    manager: ITfUIElementMgr,
    id: Cell<Option<u32>>,
    data: Rc<Snapshot>,
    pending: RefCell<Option<(u64, Request)>>,
}

impl Session {
    /// A host-rendered page is usable even though our HWND has never painted it.
    pub(super) fn revision(&self) -> Option<u64> {
        (self.data.active.get() && !self.data.ime_draws())
            .then(|| self.data.frame.borrow().page_revision)
    }
}

#[implement(ITfCandidateListUIElementBehavior)]
struct CandidateElement {
    data: Rc<Snapshot>,
    // Applications may retain the interface after EndUIElement.
    _dll: DllRef,
}

impl CandidateElement_Impl {
    fn owner(&self) -> Result<Rc<RefCell<State>>> {
        let state = self
            .data
            .owner
            .upgrade()
            .ok_or_else(|| windows::core::Error::from_hresult(E_FAIL))?;
        let current =
            state.borrow().candidate_ui.as_ref().is_some_and(|session| {
                Rc::ptr_eq(&session.data, &self.data) && self.data.active.get()
            });
        if !current {
            return Err(E_FAIL.into());
        }
        Ok(state)
    }

    fn send(&self, request: Request) -> Result<()> {
        let state = self.owner()?;
        let (session, hwnd) = {
            let s = state.borrow();
            (
                s.candidate_ui.clone().unwrap(),
                s.window.as_ref().map(CandidateWindow::hwnd),
            )
        };
        let hwnd = hwnd
            .filter(|hwnd| !hwnd.is_invalid())
            .ok_or_else(|| windows::core::Error::from_hresult(E_FAIL))?;
        if session.pending.borrow().is_some() {
            return Err(E_FAIL.into());
        }
        // TSF forbids ending its UIElement while notifying an application's sink.
        // Return to the message loop before changing the engine or requesting edits.
        unsafe {
            PostMessageW(
                Some(hwnd),
                ui::WM_HOST_CANDIDATE_ACTION,
                WPARAM(0),
                LPARAM(0),
            )?;
        }
        *session.pending.borrow_mut() = Some((self.data.frame.borrow().page_revision, request));
        Ok(())
    }
}

pub(super) fn dispatch_pending(state: &Rc<RefCell<State>>) {
    let session = state.borrow().candidate_ui.clone();
    let Some(session) = session else {
        return;
    };
    let pending = session.pending.borrow_mut().take();
    let Some((revision, request)) = pending else {
        return;
    };
    if !session.data.active.get() || revision != session.data.frame.borrow().page_revision {
        return;
    }
    let Some(context) = session.data.context.clone() else {
        return;
    };
    let Some(frame) = call(state, &request) else {
        return;
    };
    apply(state, Some(&context), frame, false);
}

impl ITfUIElement_Impl for CandidateElement_Impl {
    fn GetDescription(&self) -> Result<BSTR> {
        Ok(BSTR::from("FreeType 候选"))
    }
    fn GetGUID(&self) -> Result<GUID> {
        Ok(CANDIDATE_GUID)
    }
    fn Show(&self, show: BOOL) -> Result<()> {
        let state = self.owner()?;
        self.data.show.set(show.as_bool());
        let frame = self.data.frame.borrow().clone();
        render(&state, &frame, self.data.ime_draws());
        Ok(())
    }
    fn IsShown(&self) -> Result<BOOL> {
        Ok((self.data.active.get()
            && self.data.ime_draws()
            && self.data.owner.upgrade().is_some_and(|state| {
                state
                    .borrow()
                    .window
                    .as_ref()
                    .is_some_and(CandidateWindow::visible)
            }))
        .into())
    }
}

impl ITfCandidateListUIElement_Impl for CandidateElement_Impl {
    fn GetUpdatedFlags(&self) -> Result<u32> {
        Ok(TF_CLUIE_DOCUMENTMGR
            | TF_CLUIE_COUNT
            | TF_CLUIE_SELECTION
            | TF_CLUIE_STRING
            | TF_CLUIE_PAGEINDEX
            | TF_CLUIE_CURRENTPAGE)
    }
    fn GetDocumentMgr(&self) -> Result<ITfDocumentMgr> {
        let context = self
            .data
            .context
            .as_ref()
            .ok_or_else(|| windows::core::Error::from_hresult(E_FAIL))?;
        unsafe { context.GetDocumentMgr() }
    }
    fn GetCount(&self) -> Result<u32> {
        Ok(self.data.frame.borrow().candidates.len() as u32)
    }
    fn GetSelection(&self) -> Result<u32> {
        Ok(self.data.selection.get())
    }
    fn GetString(&self, index: u32) -> Result<BSTR> {
        self.data
            .frame
            .borrow()
            .candidates
            .get(index as usize)
            .map(|text| BSTR::from(text.as_str()))
            .ok_or_else(|| E_INVALIDARG.into())
    }
    fn GetPageIndex(&self, indices: *mut u32, capacity: u32, count: *mut u32) -> Result<()> {
        if count.is_null() {
            return Err(E_POINTER.into());
        }
        let pages = self.data.pages.borrow();
        unsafe {
            *count = pages.len() as u32;
        }
        if indices.is_null() {
            return if capacity == 0 {
                Ok(())
            } else {
                Err(E_POINTER.into())
            };
        }
        if (capacity as usize) < pages.len() {
            return Err(E_INVALIDARG.into());
        }
        unsafe {
            std::ptr::copy_nonoverlapping(pages.as_ptr(), indices, pages.len());
        }
        Ok(())
    }
    fn SetPageIndex(&self, indices: *const u32, count: u32) -> Result<()> {
        self.owner()?;
        let total = self.GetCount()?;
        if count == 0 || count > total {
            return Err(E_INVALIDARG.into());
        }
        if indices.is_null() {
            return Err(E_POINTER.into());
        }
        let pages = unsafe { std::slice::from_raw_parts(indices, count as usize) };
        if pages[0] != 0
            || pages.iter().any(|&index| index >= total)
            || pages.windows(2).any(|p| p[0] >= p[1])
        {
            return Err(E_INVALIDARG.into());
        }
        *self.data.pages.borrow_mut() = pages.to_vec();
        Ok(())
    }
    fn GetCurrentPage(&self) -> Result<u32> {
        Ok(self
            .data
            .pages
            .borrow()
            .partition_point(|&start| start <= self.data.selection.get())
            .saturating_sub(1) as u32)
    }
}

impl ITfCandidateListUIElementBehavior_Impl for CandidateElement_Impl {
    fn SetSelection(&self, index: u32) -> Result<()> {
        self.owner()?;
        if index >= self.GetCount()? {
            return Err(E_INVALIDARG.into());
        }
        self.data.selection.set(index);
        Ok(())
    }
    fn Finalize(&self) -> Result<()> {
        let index = self.data.selection.get() as usize;
        let revision = {
            let frame = self.data.frame.borrow();
            if index >= frame.candidates.len() {
                return Err(E_INVALIDARG.into());
            }
            frame.page_revision
        };
        self.send(Request::CandidateAction {
            revision,
            action: freetype_protocol::CandidateAction::Select { index },
        })
    }
    fn Abort(&self) -> Result<()> {
        self.send(Request::Reset { commit: false })
    }
}

pub(super) fn end(state: &Rc<RefCell<State>>) {
    let session = state.borrow_mut().candidate_ui.take();
    if let Some(session) = session {
        session.data.active.set(false);
        if let Some(id) = session.id.take() {
            if let Err(error) = unsafe { session.manager.EndUIElement(id) } {
                crate::log::write("结束系统候选失败", &error.to_string());
            }
        }
    }
}

pub(super) fn end_hint(state: &Rc<RefCell<State>>) {
    let hint = state
        .borrow()
        .candidate_ui
        .as_ref()
        .is_some_and(|session| session.data.frame.borrow().hint.is_some());
    if hint {
        end(state);
    }
}

/// Returns who draws this frame. The Begin response is per-composition and must
/// also be honored when the host did not specify the UI-less activation flag.
pub(super) fn update(state: &Rc<RefCell<State>>, frame: &Frame) -> bool {
    let wants = frame.hint.is_some() || !frame.candidates.is_empty() || frame.title.is_some();
    if !wants {
        end(state);
        return false;
    }
    let (old, context, manager, flags) = {
        let s = state.borrow();
        (
            s.candidate_ui.clone(),
            s.context.clone(),
            s.thread_mgr.clone(),
            s.activation_flags,
        )
    };
    let old = old.filter(|session| {
        let same = match (&session.data.context, &context) {
            (Some(a), Some(b)) => same_object(a, b),
            (None, None) => true,
            _ => false,
        };
        session.data.active.get()
            && same
            && session.data.frame.borrow().candidates.is_empty() == frame.candidates.is_empty()
    });
    if let Some(session) = old {
        let changed_page = session.data.frame.borrow().page_revision != frame.page_revision;
        *session.data.frame.borrow_mut() = frame.clone();
        session.data.selection.set(frame.cursor.unwrap_or(0) as u32);
        if changed_page {
            *session.data.pages.borrow_mut() = vec![0];
            session.pending.borrow_mut().take();
        }
        if let Some(id) = session.id.get() {
            if let Err(error) = unsafe { session.manager.UpdateUIElement(id) } {
                crate::log::write("更新系统候选失败", &error.to_string());
            }
        }
        return session.data.active.get() && session.data.ime_draws();
    }
    end(state);
    // Without a usable UIElement answer, only a trusted UI-less activation hides us.
    let fallback = !frame.host_candidate_ui || flags & TF_TMF_UIELEMENTENABLEDONLY == 0;
    let Some(manager) = manager.and_then(|manager| manager.cast::<ITfUIElementMgr>().ok()) else {
        return fallback;
    };
    let data = Rc::new(Snapshot {
        owner: Rc::downgrade(state),
        context,
        frame: RefCell::new(frame.clone()),
        selection: Cell::new(frame.cursor.unwrap_or(0) as u32),
        pages: RefCell::new(vec![0]),
        active: Cell::new(true),
        show: Cell::new(false),
    });
    let session = Rc::new(Session {
        manager,
        id: Cell::new(None),
        data: data.clone(),
        pending: RefCell::new(None),
    });
    state.borrow_mut().candidate_ui = Some(session.clone());
    let element: ITfCandidateListUIElementBehavior = CandidateElement {
        data: data.clone(),
        _dll: DllRef::new(),
    }
    .into();
    let initial_rev = frame.page_revision;
    let mut show = true.into();
    let mut id = 0;
    match unsafe { session.manager.BeginUIElement(&element, &mut show, &mut id) } {
        Ok(()) => {
            // Begin can reenter and end this composition before returning its ID.
            if !data.active.get() {
                let _ = unsafe { session.manager.EndUIElement(id) };
                return false;
            }
            session.id.set(Some(id));
            data.show.set(show.as_bool());
            if data.frame.borrow().page_revision != initial_rev {
                if let Err(error) = unsafe { session.manager.UpdateUIElement(id) } {
                    crate::log::write("更新系统候选失败", &error.to_string());
                }
            }
            data.active.get() && data.ime_draws()
        }
        Err(error) => {
            crate::log::write("开始系统候选失败", &error.to_string());
            end(state);
            fallback
        }
    }
}

fn render(state: &Rc<RefCell<State>>, frame: &Frame, show: bool) {
    if show {
        super::frames::paint_window(state, frame);
    } else {
        with_window(state, |window| window.update_host_frame(frame));
    }
}
