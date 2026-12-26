use borsh::{BorshDeserialize, BorshSerialize};
use pod_sdk::{Context, ObjectKind, ObjectMeta, ERR_MISSING_OBJECT, ERR_WRONG_KIND};

/// Coin represents a quantity of native tokens.
/// In the object-oriented model (like SUI), coins are objects that hold value.
#[derive(BorshSerialize, BorshDeserialize)]
pub struct Coin {
    /// The amount of tokens held by this coin object.
    pub balance: u64,
}

impl Coin {
    /// Reads the coin at `index`, refusing an object of any other kind however much
    /// its content looks like a balance.
    pub fn read(ctx: &Context, index: usize) -> Result<(Coin, ObjectMeta), u32> {
        let meta = ctx.object_meta(index).ok_or(ERR_MISSING_OBJECT)?;

        if meta.kind != ObjectKind::Coin {
            return Err(ERR_WRONG_KIND);
        }

        let coin = ctx.object(index).ok_or(ERR_MISSING_OBJECT)?;

        Ok((coin, meta))
    }
}
